package ndb

// Scan mode: pages and blocks found by their own trailers, without the
// B-trees, the allocation maps or the header.

import (
	"context"
	"errors"
	"io"
	"iter"
)

// FoundKind says what a scan found.
type FoundKind uint8

// The two kinds of structure.
const (
	FoundPage FoundKind = iota + 1
	FoundBlock
)

// String returns "page" or "block".
func (k FoundKind) String() string {
	switch k {
	case FoundPage:
		return "page"
	case FoundBlock:
		return "block"
	}
	return "unknown"
}

// Found is one page or block a scan came across. It says where the structure
// is and what its trailer says, not whether the store still uses it.
type Found struct {
	Kind   FoundKind
	Offset int64
	// Size is the number of bytes the structure occupies.
	Size int
	// PageType is the type of a page, 0 for a block.
	PageType PageType
	BID      BID
	// DataSize is the number of data bytes a block stores, 0 for a page.
	DataSize int
	// Checks says which parts of the trailer agree with the bytes and the
	// place. All are true unless [ScanDamaged] was given.
	Checks Checks
}

// ScanOption configures a scan.
type ScanOption func(*scanConfig)

type scanConfig struct {
	damaged bool
	from    int64
}

// ScanDamaged also returns structures of which either the signature or the
// checksum fails; Found.Checks says which. A page's two type bytes must agree
// either way. By default only structures that pass every check are returned.
func ScanDamaged() ScanOption { return func(c *scanConfig) { c.damaged = true } }

// ScanFrom starts the scan at offset, rounded down to a page boundary. Only
// structures that begin there or later are returned. The default is 0.
func ScanFrom(offset int64) ScanOption { return func(c *scanConfig) { c.from = offset } }

// maxPlausibleBID bounds the identifier of a block whose signature fails.
const maxPlausibleBID = 1 << 30

// scanChunk is how much of the file a scan reads at a time.
const scanChunk = 1 << 20

// Scan looks at every place of a store of size bytes where a page or a block of
// the layout can end, and returns those whose trailers hold, in the order of
// their ends. It reads the file once, in constant memory. Freed, superseded
// and orphaned structures are found like any other; data that happens to hold
// a whole store, such as an attached file, may be found too.
//
// An error is a failure to read and ends the sequence. A layout that is not
// one of the three finds nothing.
func Scan(r io.ReaderAt, size int64, layout Layout, opts ...ScanOption) iter.Seq2[Found, error] {
	return ScanContext(context.Background(), r, size, layout, opts...)
}

// ScanContext is [Scan] that stops with the context's error when it ends.
func ScanContext(ctx context.Context, r io.ReaderAt, size int64, layout Layout, opts ...ScanOption) iter.Seq2[Found, error] {
	var cfg scanConfig
	for _, o := range opts {
		o(&cfg)
	}
	return func(yield func(Found, error) bool) {
		if layout < ANSI || layout > Unicode4K || size <= 0 || cfg.from >= size {
			return
		}
		g := layout.geometry()
		from := max(cfg.from, 0)
		from -= from % int64(g.page)
		align := int64(g.align)
		// Pages start at multiples of 512 at least.
		const pageStep = 512
		// The buffer keeps the largest structure behind the chunk being read.
		keep := max(g.maxBlock, g.page)
		buf := make([]byte, keep+scanChunk)
		base, have := from, 0 // the file offset of buf[0] and the bytes held
		for end := from + align; end <= size; end += align {
			if end > base+int64(have) {
				if err := ctx.Err(); err != nil {
					yield(Found{}, err)
					return
				}
				if drop := have - keep; drop > 0 {
					copy(buf, buf[drop:have])
					base, have = base+int64(drop), keep
				}
				n := int(min(int64(len(buf)-have), size-base-int64(have)))
				got, err := r.ReadAt(buf[have:have+n], base+int64(have))
				if got < n {
					if err == nil || errors.Is(err, io.EOF) {
						err = io.ErrUnexpectedEOF
					}
					yield(Found{}, err)
					return
				}
				have += n
			}
			at := int(end - base)
			if start := end - int64(g.page); start >= from && start%pageStep == 0 {
				if f, ok := scanPage(buf[at-g.page:at], layout, start, cfg.damaged); ok {
					if !yield(f, nil) {
						return
					}
				}
			}
			if f, ok := scanBlock(buf[:at], layout, end, end-from, cfg.damaged); ok {
				if !yield(f, nil) {
					return
				}
			}
		}
	}
}

func scanPage(b []byte, layout Layout, offset int64, damaged bool) (Found, bool) {
	g := layout.geometry()
	t := PageType(b[g.page-g.pageTrailer])
	if t < firstPageType || t > lastPageType || b[g.page-g.pageTrailer+1] != byte(t) {
		return Found{}, false
	}
	p, ok, _ := ParsePage(b, layout, offset)
	if !ok {
		return Found{}, false
	}
	c := p.Checks
	switch {
	case c.Signature && c.CRC && c.BID:
	case !damaged:
		return Found{}, false
	// A map page's signature is zero, which says nothing.
	case !c.CRC && (p.Type.IsAllocationMap() || !c.Signature || !c.BID):
		return Found{}, false
	}
	return Found{Kind: FoundPage, Offset: offset, Size: g.page, PageType: p.Type, BID: p.BID, Checks: c}, true
}

// scanBlock reads the block that ends where b does, which is at end in the
// file and may be at most room bytes long.
func scanBlock(b []byte, layout Layout, end, room int64, damaged bool) (Found, bool) {
	g := layout.geometry()
	if len(b) < g.align {
		return Found{}, false
	}
	t := b[len(b)-g.blockTrailer:]
	n := int(le.Uint16(t))
	if n == 0 || n > g.maxBlock-g.blockTrailer {
		return Found{}, false
	}
	total := layout.BlockExtent(n)
	if int64(total) > room || total > len(b) {
		return Found{}, false
	}
	s := trailer(t, layout)
	if s.BID == 0 {
		return Found{}, false
	}
	offset := end - int64(total)
	c := Checks{Type: true, BID: true, Signature: s.Signature == Signature(offset, s.BID)}
	// Identifiers are counted up from the start of a store, so a huge one is
	// ordinary data, not a trailer with a wrong signature. This also spares
	// the checksum at most places of a store.
	if !c.Signature && (!damaged || s.BID >= maxPlausibleBID) {
		return Found{}, false
	}
	c.CRC = CRC(0, b[len(b)-total:][:n]) == s.CRC
	if !c.CRC && !(damaged && c.Signature) {
		return Found{}, false
	}
	return Found{Kind: FoundBlock, Offset: offset, Size: total, BID: s.BID, DataSize: n, Checks: c}, true
}
