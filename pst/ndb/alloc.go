package ndb

import "math/bits"

// Allocation summarises the allocation maps.
type Allocation struct {
	// Maps is the number of allocation map pages the file's length calls for,
	// and Invalid the number of them that cannot be read or fail a check.
	Maps, Invalid int
	// Free is the number of bytes the valid maps mark free and DeclaredFree
	// the number the header states.
	Free, DeclaredFree uint64
}

// MapPage is one allocation map page (MS-PST section 2.2.2.7.2).
type MapPage struct {
	Offset int64
	// Read reports that the page could be read and is an allocation map;
	// Clean that it also passes every check.
	Read, Clean bool
	// Bits has a bit for each slot of the file from Offset on, the high bit of
	// each byte first; set means allocated. It is nil when Read is false.
	Bits []byte
}

// mapSpan is the number of bytes of the file one allocation map covers.
func (f *File) mapSpan() int64 {
	g := f.header.Layout.geometry()
	return int64(g.mapBytes) * 8 * g.slot
}

// Maps returns the number of allocation map pages the file's length calls for.
func (f *File) Maps() int {
	g := f.header.Layout.geometry()
	end := f.size
	if eof := f.header.Root.FileEOF; eof != 0 && eof < uint64(end) {
		end = int64(eof)
	}
	if end <= g.firstMap {
		return 0
	}
	return int((end-g.firstMap-1)/f.mapSpan()) + 1
}

// MapPage reads allocation map i, from 0. A page that cannot be read or fails a
// check is reported as a defect.
func (f *File) MapPage(i int) (MapPage, error) {
	layout := f.header.Layout
	g := layout.geometry()
	m := MapPage{Offset: g.firstMap + int64(i)*f.mapSpan()}
	if i < 0 || i >= f.Maps() || m.Offset > f.size-int64(g.page) {
		f.report(DefectAllocationPageInvalid, m.Offset)
		return m, nil
	}
	b := make([]byte, g.page)
	if err := f.read(b, m.Offset); err != nil {
		return m, err
	}
	p, ok, defects := ParsePage(b, layout, m.Offset)
	if !ok || p.Type != PageAMap {
		f.report(DefectAllocationPageInvalid, m.Offset)
		return m, nil
	}
	m.Read, m.Clean = true, len(defects) == 0
	m.Bits = p.Body[g.mapStart : g.mapStart+g.mapBytes]
	if !m.Clean {
		f.report(DefectAllocationPageInvalid, m.Offset)
	}
	return m, nil
}

// Allocation checks every allocation map and totals the free space. A total
// that differs from the header's is reported when all maps are valid.
func (f *File) Allocation() (Allocation, error) {
	a := Allocation{Maps: f.Maps(), DeclaredFree: f.header.Root.AMapFree}
	slot := uint64(f.header.Layout.geometry().slot)
	for i := range a.Maps {
		m, err := f.MapPage(i)
		if err != nil {
			return a, err
		}
		if !m.Clean {
			a.Invalid++
			continue
		}
		for _, b := range m.Bits {
			a.Free += uint64(8-bits.OnesCount8(b)) * slot
		}
	}
	if a.Invalid == 0 && a.Free != a.DeclaredFree {
		f.report(DefectAMapFreeSpaceMismatch, 0)
	}
	return a, nil
}

// Allocated reports whether the maps mark every slot that the length bytes at
// offset touch. Bytes before the first map are always allocated; bytes past the
// last map, or under an unreadable one, are not.
func (f *File) Allocated(offset, length int64) (bool, error) {
	g := f.header.Layout.geometry()
	if offset < 0 || length < 0 || offset > 1<<62 || length > 1<<62 {
		return false, nil
	}
	end := offset + length
	offset = max(offset, g.firstMap)
	span := f.mapSpan()
	for offset < end {
		i := (offset - g.firstMap) / span
		if i >= int64(f.Maps()) {
			return false, nil
		}
		m, err := f.MapPage(int(i))
		if !m.Read || err != nil {
			return false, err
		}
		for ; offset < end && offset < m.Offset+span; offset = (offset/g.slot + 1) * g.slot {
			s := (offset - m.Offset) / g.slot
			if m.Bits[s/8]&(0x80>>(s%8)) == 0 {
				return false, nil
			}
		}
	}
	return true, nil
}

// DensityList is the list of allocation maps by free space (MS-PST section
// 2.2.2.7.4). It is only a hint to writers.
type DensityList struct {
	Flags       uint8
	CurrentPage uint32
	Entries     []DensityEntry
}

// DensityEntry is one map of the density list.
type DensityEntry struct {
	// Map is the number of the allocation map and Free its free slots.
	Map, Free int
}

// DensityList reads the density list. ok is false when the file has none or it
// is damaged, the latter with a defect.
func (f *File) DensityList() (d DensityList, ok bool, err error) {
	layout := f.header.Layout
	g := layout.geometry()
	if g.densityList > f.size-int64(g.page) {
		return d, false, nil
	}
	b := make([]byte, g.page)
	if err := f.read(b, g.densityList); err != nil {
		return d, false, err
	}
	p, isPage, defects := ParsePage(b, layout, g.densityList)
	if !isPage || p.Type != PageDensityList {
		return d, false, nil
	}
	// Eight bytes of fields come before the entries and twelve of padding
	// after them.
	count := int(p.Body[1])
	if len(defects) > 0 || count > (len(p.Body)-20)/4 {
		f.report(DefectDensityListInvalid, g.densityList)
		return d, false, nil
	}
	d = DensityList{Flags: p.Body[0], CurrentPage: le.Uint32(p.Body[4:])}
	for i := range count {
		v := le.Uint32(p.Body[8+4*i:])
		d.Entries = append(d.Entries, DensityEntry{int(v & 0xfffff), int(v >> 20)})
	}
	return d, true, nil
}
