package ndb

import (
	"cmp"
	"io"
	"slices"
)

// index is the nodes and blocks a File is read by in place of its B-trees.
type index struct {
	nodes  map[NID]Node
	sorted []NID
	blocks map[uint64]Block
	bids   []uint64
}

// NewIndexedFile reads a store by the nodes and blocks the caller lists, not by
// the B-trees of its header: a store whose trees are damaged can be read by an
// index rebuilt with [Scan]. Of the header only the layout, the encryption, the
// version and the magic numbers matter. Of two entries with one identifier the
// first counts.
//
// The entries are taken as given. A block that fails its checks is returned
// with a defect, as [File.ReadBlock] does, so a caller that must not take
// overwritten bytes for a block's data lists only blocks it has verified. A
// data tree of two levels ends at its first missing branch, so that no later
// block takes its place.
func NewIndexedFile(r io.ReaderAt, size int64, h Header, nodes []Node, blocks []Block, opts ...Option) *File {
	limits := newLimits(opts)
	ix := &index{nodes: make(map[NID]Node, len(nodes)), blocks: make(map[uint64]Block, len(blocks))}
	for _, n := range nodes {
		if _, ok := ix.nodes[n.NID]; !ok {
			ix.nodes[n.NID] = n
			ix.sorted = append(ix.sorted, n.NID)
		}
	}
	for _, b := range blocks {
		if _, ok := ix.blocks[b.BID.key()]; !ok {
			ix.blocks[b.BID.key()] = b
			ix.bids = append(ix.bids, b.BID.key())
		}
	}
	slices.SortFunc(ix.sorted, cmp.Compare[NID])
	slices.Sort(ix.bids)
	return &File{r: r, size: max(size, 0), header: h, limits: limits, log: &defectLog{max: limits.MaxDefects}, index: ix}
}
