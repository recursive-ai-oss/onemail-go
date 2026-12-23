package pst

import (
	"maps"
	"slices"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// readNameIDs gives the names the file's map already has their identifiers,
// and finds where new ones go on.
func (e *Editor) readNameIDs() (nameTable, error) {
	t := nameTable{ids: map[mapi.PropertyName]uint16{}}
	for _, id := range slices.Sorted(maps.Keys(e.store.names)) {
		if _, ok := t.ids[e.store.names[id]]; !ok {
			t.ids[e.store.names[id]] = uint16(id)
		}
	}
	entries, err := e.nameStream(nameEntries)
	if err != nil {
		return t, err
	}
	// An index in use, readable or not, is never given to another name.
	for ; len(entries) >= 8; entries = entries[8:] {
		t.base = max(t.base, int(le.Uint16(entries[6:]))+1)
	}
	return t, nil
}

func (e *Editor) nameStream(id uint16) ([]byte, error) {
	h, err := ltp.OpenNode(e.db.File(), ndb.NIDNameToIDMap, ltp.WithLimits(e.store.limits.Structure))
	if err != nil {
		return nil, err
	}
	pc, err := h.PropertyContext()
	if pc == nil || err != nil {
		return nil, err
	}
	p, ok, err := pc.Property(id)
	if !ok || err != nil {
		return nil, err
	}
	return p.Value.Bytes()
}

// writeNames adds to the name map the names given since the last commit. What
// the map holds is kept as it is.
func (e *Editor) writeNames() error {
	if len(e.items.names.names) == 0 {
		return nil
	}
	return e.properties(ndb.NIDNameToIDMap, func(pe *ltp.PropertyEditor, pc *ltp.PropertyContext, _ ndb.Node) error {
		read := func(id uint16) ([]byte, bool, error) {
			p, ok, err := pc.Property(id)
			if !ok || err != nil {
				return nil, false, err
			}
			b, err := p.Value.Bytes()
			if err == nil && (b == nil && p.Value.Storage() != ltp.Empty || p.Value.Incomplete()) {
				err = ltp.ErrRewrite
			}
			return b, true, err
		}
		m := newNameStreams()
		var err error
		if m.guids, _, err = read(nameGUIDs); err != nil {
			return err
		}
		if m.entries, _, err = read(nameEntries); err != nil {
			return err
		}
		if m.text, _, err = read(nameStrings); err != nil {
			return err
		}
		for i := 0; (i+1)*16 <= len(m.guids); i++ {
			if g := mapi.GUID(m.guids[i*16:]); m.index[g] == 0 {
				m.index[g] = guidListed + i
			}
		}
		// A map says how many buckets it hashes into.
		if b, ok, err := read(0x0001); err != nil {
			return err
		} else if ok && len(b) == 4 {
			if n := le.Uint32(b); n > 0 && n <= 0x1000 {
				m.buckets = make([][]byte, n)
			}
		} else if err := pe.Set(0x0001, mapi.TypeInt32, int32Field(0x0001, nameBuckets).value); err != nil {
			return err
		}
		for i := range m.buckets {
			if m.buckets[i], _, err = read(uint16(0x1000 + i)); err != nil {
				return err
			}
		}
		before := make([]int, len(m.buckets))
		for i, b := range m.buckets {
			before[i] = len(b)
		}
		for i, n := range e.items.names.names {
			if err := m.add(e.items.names.base+i, n); err != nil {
				return err
			}
		}
		set := func(id uint16, b []byte) error {
			return pe.Set(id, mapi.TypeBinary, bytesField(id, mapi.TypeBinary, b).value)
		}
		if err := set(nameGUIDs, m.guids); err != nil {
			return err
		}
		if err := set(nameEntries, m.entries); err != nil {
			return err
		}
		if err := set(nameStrings, m.text); err != nil {
			return err
		}
		for i, b := range m.buckets {
			if len(b) != before[i] {
				if err := set(uint16(0x1000+i), b); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
