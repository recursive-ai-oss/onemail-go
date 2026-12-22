// Package psttest builds small node databases for tests, from MS-PST section
// 2.2. It writes what the readers need and nothing more: no allocation maps.
package psttest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"slices"

	"recursiveai.org/go/onemail/pst/ndb"
)

var le = binary.LittleEndian

// Builder collects blocks and nodes and writes them as a store.
type Builder struct {
	Layout     ndb.Layout
	Encryption ndb.Encryption
	// Compress deflates data blocks, in the 4 KiB layout only.
	Compress bool

	next   uint64
	blocks []block
	nodes  []ndb.Node
}

type block struct {
	id   ndb.BID
	data []byte
}

// Block adds a data block and returns its identifier.
func (b *Builder) Block(data []byte) ndb.BID { return b.add(data, 0) }

// Internal adds a block of a data or subnode tree.
func (b *Builder) Internal(data []byte) ndb.BID { return b.add(data, 2) }

func (b *Builder) add(data []byte, internal uint64) ndb.BID {
	b.next++
	id := ndb.BID(b.next<<2 | internal)
	b.blocks = append(b.blocks, block{id, slices.Clone(data)})
	return id
}

func (b *Builder) id(out []byte, v uint64) []byte {
	if b.Layout == ndb.ANSI {
		return le.AppendUint32(out, uint32(v))
	}
	return le.AppendUint64(out, v)
}

// DataTree adds an XBLOCK over one data block per leaf.
func (b *Builder) DataTree(leaves ...[]byte) ndb.BID {
	total := 0
	var ids []byte
	for _, l := range leaves {
		total += len(l)
		ids = b.id(ids, uint64(b.Block(l)))
	}
	head := []byte{1, 1}
	head = le.AppendUint16(head, uint16(len(leaves)))
	head = le.AppendUint32(head, uint32(total))
	return b.Internal(append(head, ids...))
}

// Subnodes adds an SLBLOCK.
func (b *Builder) Subnodes(entries ...ndb.Subnode) ndb.BID {
	out := []byte{2, 0}
	out = le.AppendUint16(out, uint16(len(entries)))
	if b.Layout != ndb.ANSI {
		out = append(out, 0, 0, 0, 0)
	}
	for _, e := range entries {
		out = b.id(b.id(b.id(out, uint64(e.NID)), uint64(e.Data)), uint64(e.Sub))
	}
	return b.Internal(out)
}

// Node adds an entry to the node B-tree.
func (b *Builder) Node(n ndb.Node) { b.nodes = append(b.nodes, n) }

type geometry struct {
	page, pageTrailer, blockTrailer, footer, start int
}

func (b *Builder) geometry() geometry {
	switch b.Layout {
	case ndb.ANSI:
		return geometry{512, 12, 12, 496, 0x4800}
	case ndb.Unicode4K:
		return geometry{4096, 24, 24, 4056, 0x23000}
	}
	return geometry{512, 16, 16, 488, 0x4800}
}

// Build writes the store. It can be called once.
func (b *Builder) Build() []byte {
	g := b.geometry()
	out := make([]byte, g.start)
	var bbt [][]byte
	var bbtKeys []uint64
	for _, blk := range b.blocks {
		data, plain := blk.data, len(blk.data)
		if !blk.id.IsInternal() {
			ndb.Encode(data, b.Encryption, blk.id)
			if b.Compress && b.Layout == ndb.Unicode4K {
				var z bytes.Buffer
				w := zlib.NewWriter(&z)
				w.Write(data)
				w.Close()
				if z.Len() < len(data) {
					data = z.Bytes()
				}
			}
		}
		offset := len(out)
		extent := make([]byte, b.Layout.BlockExtent(len(data)))
		copy(extent, data)
		t := extent[len(extent)-g.blockTrailer:]
		le.PutUint16(t, uint16(len(data)))
		le.PutUint16(t[2:], ndb.Signature(int64(offset), blk.id))
		if b.Layout == ndb.ANSI {
			le.PutUint32(t[4:], uint32(blk.id))
			le.PutUint32(t[8:], ndb.CRC(0, data))
		} else {
			le.PutUint32(t[4:], ndb.CRC(0, data))
			le.PutUint64(t[8:], uint64(blk.id))
		}
		if b.Layout == ndb.Unicode4K {
			le.PutUint16(t[16:], 2)
			le.PutUint16(t[18:], uint16(plain))
		}
		out = append(out, extent...)
		e := b.id(b.id(nil, uint64(blk.id)), uint64(offset))
		e = le.AppendUint16(le.AppendUint16(e, uint16(len(data))), 2)
		if b.Layout != ndb.ANSI {
			e = append(e, 0, 0, 0, 0)
		}
		bbt = append(bbt, e)
		bbtKeys = append(bbtKeys, uint64(blk.id))
	}
	slices.SortFunc(b.nodes, func(x, y ndb.Node) int { return int(x.NID) - int(y.NID) })
	var nbt [][]byte
	var nbtKeys []uint64
	for _, n := range b.nodes {
		e := b.id(b.id(b.id(nil, uint64(n.NID)), uint64(n.Data)), uint64(n.Sub))
		e = le.AppendUint32(e, uint32(n.Parent))
		if b.Layout != ndb.ANSI {
			e = append(e, 0, 0, 0, 0)
		}
		nbt = append(nbt, e)
		nbtKeys = append(nbtKeys, uint64(n.NID))
	}
	out = append(out, make([]byte, (g.page-len(out)%g.page)%g.page)...)
	var pages uint64
	var tree func(typ ndb.PageType, level int, keys []uint64, entries [][]byte) (ndb.BID, int)
	tree = func(typ ndb.PageType, level int, keys []uint64, entries [][]byte) (ndb.BID, int) {
		size := 0
		if len(entries) > 0 {
			size = len(entries[0])
		} else {
			size = g.footer / 8
		}
		room := g.footer / size
		var upKeys []uint64
		var up [][]byte
		var id ndb.BID
		var at int
		for i := 0; i == 0 || i < len(entries); i += room {
			part := entries[i:min(i+room, len(entries))]
			pages++
			id, at = ndb.BID(pages<<2), len(out)
			p := make([]byte, g.page)
			copy(p, bytes.Join(part, nil))
			f := p[g.footer:]
			if b.Layout == ndb.Unicode4K {
				le.PutUint16(f, uint16(len(part)))
				le.PutUint16(f[2:], uint16(room))
				f[4], f[5] = byte(size), byte(level)
			} else {
				f[0], f[1], f[2], f[3] = byte(len(part)), byte(room), byte(size), byte(level)
			}
			b.seal(p, typ, id, int64(at))
			out = append(out, p...)
			if len(part) > 0 {
				upKeys = append(upKeys, keys[i])
				up = append(up, b.id(b.id(b.id(nil, keys[i]), uint64(id)), uint64(at)))
			}
		}
		if len(up) > 1 {
			return tree(typ, level+1, upKeys, up)
		}
		return id, at
	}
	bbtID, bbtAt := tree(ndb.PageBlockBTree, 0, bbtKeys, bbt)
	nbtID, nbtAt := tree(ndb.PageNodeBTree, 0, nbtKeys, nbt)
	b.header(out, nbtID, nbtAt, bbtID, bbtAt)
	return out
}

func (b *Builder) seal(p []byte, typ ndb.PageType, id ndb.BID, offset int64) {
	g := b.geometry()
	body, t := p[:g.page-g.pageTrailer], p[g.page-g.pageTrailer:]
	t[0], t[1] = byte(typ), byte(typ)
	le.PutUint16(t[2:], ndb.Signature(offset, id))
	if b.Layout == ndb.ANSI {
		le.PutUint32(t[4:], uint32(id))
		le.PutUint32(t[8:], ndb.CRC(0, body))
	} else {
		le.PutUint32(t[4:], ndb.CRC(0, body))
		le.PutUint64(t[8:], uint64(id))
	}
}

func (b *Builder) header(out []byte, nbtID ndb.BID, nbtAt int, bbtID ndb.BID, bbtAt int) {
	copy(out, "!BDN")
	copy(out[8:], "SM")
	le.PutUint16(out[12:], 19)
	out[14], out[15] = 1, 1
	if b.Layout == ndb.ANSI {
		le.PutUint16(out[10:], 14)
		r := out[164:]
		le.PutUint32(r[4:], uint32(len(out)))
		for i, v := range []uint32{uint32(nbtID), uint32(nbtAt), uint32(bbtID), uint32(bbtAt)} {
			le.PutUint32(r[20+4*i:], v)
		}
		r[36] = 2
		out[460], out[461] = 0x80, byte(b.Encryption)
	} else {
		if b.Layout == ndb.Unicode4K {
			le.PutUint16(out[10:], 36)
		} else {
			le.PutUint16(out[10:], 23)
		}
		r := out[180:]
		le.PutUint64(r[4:], uint64(len(out)))
		for i, v := range []uint64{uint64(nbtID), uint64(nbtAt), uint64(bbtID), uint64(bbtAt)} {
			le.PutUint64(r[36+8*i:], v)
		}
		r[68] = 2
		out[512], out[513] = 0x80, byte(b.Encryption)
		le.PutUint32(out[524:], ndb.CRC(0, out[8:524]))
	}
	le.PutUint32(out[4:], ndb.CRC(0, out[8:479]))
}
