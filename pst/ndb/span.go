package ndb

import "recursiveai.org/go/onemail/item"

// PageType is the type a page trailer states.
type PageType uint8

// The page types (MS-PST section 2.2.2.7.1).
const (
	PageBlockBTree  PageType = 0x80
	PageNodeBTree   PageType = 0x81
	PageFreeMap     PageType = 0x82
	PagePageMap     PageType = 0x83
	PageAMap        PageType = 0x84
	PageFreePageMap PageType = 0x85
	PageDensityList PageType = 0x86
	firstPageType            = PageBlockBTree
	lastPageType             = PageDensityList
)

// IsAllocationMap reports a map page, whose signature is zero.
func (t PageType) IsAllocationMap() bool { return t >= PageFreeMap && t <= PageFreePageMap }

// Checks says which parts of a trailer agree with the bytes and the place.
type Checks struct {
	// Type: the two type bytes of a page agree. Always true of a block.
	Type bool
	// Signature: the signature matches the offset and identifier.
	Signature bool
	// CRC: the checksum matches the bytes.
	CRC bool
	// BID: the identifier is plausible for the structure: a map page's is its
	// offset, anything else's is not zero.
	BID bool
}

// Page is a page parsed from its bytes.
type Page struct {
	Type      PageType
	BID       BID
	Signature uint16
	CRC       uint32
	Checks    Checks
	// Body is the page without its trailer. It shares the parsed bytes.
	Body []byte
}

// ParsePage reads the page that starts b, as found at offset. ok is false when
// b is shorter than a page or its trailer names no page type.
func ParsePage(b []byte, layout Layout, offset int64) (p Page, ok bool, defects []item.Defect) {
	g := layout.geometry()
	if len(b) < g.page {
		return Page{}, false, nil
	}
	body, t := b[:g.page-g.pageTrailer], b[g.page-g.pageTrailer:g.page]
	typ, rep := PageType(t[0]), PageType(t[1])
	if typ < firstPageType || typ > lastPageType {
		// The repeat still tells what a page with one damaged byte is.
		if rep < firstPageType || rep > lastPageType {
			return Page{}, false, nil
		}
		typ = rep
	}
	p = Page{Type: typ, Signature: le.Uint16(t[2:]), Body: body}
	if layout == ANSI {
		p.BID, p.CRC = BID(le.Uint32(t[4:])), le.Uint32(t[8:])
	} else {
		p.CRC, p.BID = le.Uint32(t[4:]), BID(le.Uint64(t[8:]))
	}
	p.Checks = Checks{Type: t[0] == t[1], CRC: CRC(0, body) == p.CRC, BID: p.BID != 0}
	// ANSI writers differ on whether a map's checksum covers the padding
	// before the bits (MS-PST section 2.2.2.7.2.1); both are accepted.
	if !p.Checks.CRC && layout == ANSI && typ.IsAllocationMap() {
		p.Checks.CRC = CRC(0, body[g.mapStart:]) == p.CRC
	}
	if typ.IsAllocationMap() {
		p.Checks.Signature = p.Signature == 0
		p.Checks.BID = int64(p.BID) == offset
	} else {
		p.Checks.Signature = p.Signature == Signature(offset, p.BID)
	}
	report := func(ok bool, c item.Code) {
		if !ok {
			defects = append(defects, defect(c, offset))
		}
	}
	report(p.Checks.Type, DefectPageTypeRepeatMismatch)
	report(p.Checks.Signature, DefectPageSignatureMismatch)
	report(p.Checks.CRC, DefectPageCRCMismatch)
	report(p.Checks.BID, DefectPageBIDMismatch)
	return p, true, defects
}

// BlockSpan is a block parsed from its bytes.
type BlockSpan struct {
	BID BID
	// DataLength is the number of data bytes stored and TotalLength the number
	// of bytes the block occupies.
	DataLength, TotalLength int
	// UncompressedLength is the length of the data once decompressed, which is
	// DataLength unless the block is compressed.
	UncompressedLength int
	Signature          uint16
	CRC                uint32
	Checks             Checks
	// Data is the data as stored: still compressed or obfuscated. It shares
	// the parsed bytes.
	Data []byte
}

// ParseBlock reads b as one whole block, its trailer at the end, as found at
// offset. ok is false when b cannot be a block: its length is not that of a
// block with the data length the trailer states.
func ParseBlock(b []byte, layout Layout, offset int64) (s BlockSpan, ok bool, defects []item.Defect) {
	g := layout.geometry()
	if len(b) < g.align || len(b) > g.maxBlock || len(b)%g.align != 0 {
		return BlockSpan{}, false, nil
	}
	t := b[len(b)-g.blockTrailer:]
	n := int(le.Uint16(t))
	if n == 0 || layout.BlockExtent(n) != len(b) {
		return BlockSpan{}, false, nil
	}
	s = trailer(t, layout)
	s.TotalLength, s.Data = len(b), b[:n]
	s.Checks = Checks{
		Type:      true,
		Signature: s.Signature == Signature(offset, s.BID),
		CRC:       CRC(0, s.Data) == s.CRC,
		BID:       s.BID != 0,
	}
	if !s.Checks.Signature {
		defects = append(defects, defect(DefectBlockSignatureMismatch, offset))
	}
	if !s.Checks.CRC {
		defects = append(defects, defect(DefectBlockCRCMismatch, offset))
	}
	return s, true, defects
}

// trailer reads the fields of a block trailer (MS-PST section 2.2.2.8.1).
func trailer(t []byte, layout Layout) BlockSpan {
	s := BlockSpan{DataLength: int(le.Uint16(t)), Signature: le.Uint16(t[2:])}
	s.UncompressedLength = s.DataLength
	if layout == ANSI {
		s.BID, s.CRC = BID(le.Uint32(t[4:])), le.Uint32(t[8:])
		return s
	}
	s.CRC, s.BID = le.Uint32(t[4:]), BID(le.Uint64(t[8:]))
	if layout == Unicode4K {
		if n := int(le.Uint16(t[18:])); n != 0 {
			s.UncompressedLength = n
		}
	}
	return s
}

// BTreePage is the content of a page of the node or block B-tree.
type BTreePage struct {
	// Level is 0 for a leaf.
	Level int
	// Keys holds the key of each entry, in the order stored: a NID in the node
	// B-tree, a BID in the block B-tree.
	Keys []uint64
	// Children holds the pages below a page of level above 0.
	Children []BREF
	// Nodes holds the entries of a leaf of the node B-tree and Blocks those of
	// a leaf of the block B-tree.
	Nodes  []Node
	Blocks []Block
}

const maxBTreeLevels = 8

// ParseBTreePage reads the entries of a page of the node or block B-tree. ok is
// false for another kind of page and for one whose entries cannot be read.
// Entries whose key does not increase are left out. offset is only used to
// place defects.
func ParseBTreePage(p Page, layout Layout, offset int64) (t BTreePage, ok bool, defects []item.Defect) {
	if p.Type != PageNodeBTree && p.Type != PageBlockBTree {
		return BTreePage{}, false, nil
	}
	g := layout.geometry()
	report := func(c item.Code) { defects = append(defects, defect(c, offset)) }
	fields := 4
	if layout == Unicode4K {
		fields = 6
	}
	if len(p.Body) < g.footer+fields {
		return BTreePage{}, false, nil
	}
	f := p.Body[g.footer:]
	var count, most, size, level int
	if layout == Unicode4K {
		count, most, size, level = int(le.Uint16(f)), int(le.Uint16(f[2:])), int(f[4]), int(f[5])
	} else {
		count, most, size, level = int(f[0]), int(f[1]), int(f[2]), int(f[3])
	}
	if level > maxBTreeLevels {
		report(DefectBTreeTooDeep)
		return BTreePage{}, false, defects
	}
	w := g.idSize
	need := 3 * w
	switch {
	case level > 0:
	case p.Type == PageNodeBTree:
		need = 4 * w
	case w == 4:
		need = 12
	default:
		need = 20
	}
	if size < need {
		report(DefectBTreeBadGeometry)
		return BTreePage{}, false, defects
	}
	if count > most || count*size > g.footer {
		report(DefectBTreeBadGeometry)
		count = min(count, g.footer/size)
	}
	id := func(e []byte, i int) uint64 {
		if w == 4 {
			return uint64(le.Uint32(e[4*i:]))
		}
		return le.Uint64(e[8*i:])
	}
	t.Level = level
	t.Keys = make([]uint64, 0, count)
	for i := range count {
		e := p.Body[i*size:]
		key := id(e, 0)
		if p.Type == PageNodeBTree {
			key &= 0xffffffff
		} else {
			key &^= 1
		}
		if n := len(t.Keys); n > 0 && key <= t.Keys[n-1] {
			report(DefectBTreeKeyOrder)
			continue
		}
		t.Keys = append(t.Keys, key)
		switch {
		case level > 0:
			t.Children = append(t.Children, BREF{BID(id(e, 1)), int64(id(e, 2))})
		case p.Type == PageNodeBTree:
			t.Nodes = append(t.Nodes, Node{NID(id(e, 0)), BID(id(e, 1)), BID(id(e, 2)), NID(le.Uint32(e[3*w:]))})
		default:
			t.Blocks = append(t.Blocks, Block{BID(id(e, 0)), int64(id(e, 1)), int(le.Uint16(e[2*w:])), le.Uint16(e[2*w+2:])})
		}
	}
	return t, true, defects
}
