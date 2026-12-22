package pst

import (
	"iter"
	"maps"
	"slices"
	"unicode/utf16"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ndb"
)

// The properties of the name-to-ID map (MS-PST section 2.4.7).
const (
	nameGUIDs   = 0x0002
	nameEntries = 0x0003
	nameStrings = 0x0004
)

// NamedProperty returns the name the store gives a property identifier of
// 0x8000 and above.
func (s *Store) NamedProperty(id mapi.ID) (mapi.PropertyName, bool) {
	n, ok := s.names[id]
	return n, ok
}

// NamedProperties lists the store's named properties in identifier order.
func (s *Store) NamedProperties() iter.Seq2[mapi.ID, mapi.PropertyName] {
	return func(yield func(mapi.ID, mapi.PropertyName) bool) {
		for _, id := range slices.Sorted(maps.Keys(s.names)) {
			if !yield(id, s.names[id]) {
				return
			}
		}
	}
}

// readNames reads the name-to-ID map. A map that cannot be read leaves the
// properties without names.
func (s *Store) readNames() error {
	r, err := s.node(ndb.NIDNameToIDMap)
	if r == nil || err != nil {
		return err
	}
	pc, err := r.context()
	if pc == nil || err != nil {
		return err
	}
	defer r.done()
	var streams [3][]byte
	for i, id := range []uint16{nameGUIDs, nameEntries, nameStrings} {
		p, ok, err := pc.Property(id)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		prop, ok, err := r.property(p.ID, p.Type, p.Value)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if n, err := prop.ValueSize(0); err != nil || n > s.limits.Structure.MaxValueBytes {
			r.report(DefectValueUnreadable)
			continue
		}
		if streams[i], err = prop.Bytes(); err != nil {
			return err
		}
	}
	guids, entries, text := streams[0], streams[1], streams[2]
	s.names = make(map[mapi.ID]mapi.PropertyName)
	// An entry is the number or the offset of the string, the GUID index with
	// the string flag, and the property's index from 0x8000.
	for read := 0; len(entries) >= 8; entries = entries[8:] {
		if read++; read > s.limits.MaxNamedProperties {
			r.report(DefectLimitReached)
			break
		}
		value, kind, index := le.Uint32(entries), le.Uint16(entries[4:]), le.Uint16(entries[6:])
		var name mapi.PropertyName
		switch g := int(kind >> 1); {
		case g == 1:
			name.Set = mapi.PSMapi
		case g == 2:
			name.Set = mapi.PSPublicStrings
		case g >= 3 && (g-2)*16 <= len(guids):
			copy(name.Set[:], guids[(g-3)*16:])
		case g != 0:
			r.report(DefectValueUnreadable)
			continue
		}
		if kind&1 == 0 {
			name.LID = value
		} else if name.Name = nameString(text, value); name.Name == "" {
			r.report(DefectValueUnreadable)
			continue
		}
		id := 0x8000 + int(index)
		if id > 0xffff {
			r.report(DefectValueUnreadable)
			continue
		}
		if _, ok := s.names[mapi.ID(id)]; !ok {
			s.names[mapi.ID(id)] = name
		}
	}
	return nil
}

// maxNameUnits bounds one property name, so that many entries naming one long
// string cannot multiply it.
const maxNameUnits = 1024

// nameString returns the string at an offset of the string stream: its length
// in bytes and then UTF-16LE. It is "" for one that does not fit.
func nameString(b []byte, offset uint32) string {
	if uint64(offset)+4 > uint64(len(b)) {
		return ""
	}
	b = b[offset:]
	n := uint64(le.Uint32(b))
	if n > uint64(len(b)-4) || n > 2*maxNameUnits {
		return ""
	}
	units := make([]uint16, n/2)
	for i := range units {
		units[i] = le.Uint16(b[4+2*i:])
	}
	return string(utf16.Decode(units))
}
