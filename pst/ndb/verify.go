package ndb

import (
	"math"
	"slices"
)

// checksumFailed reports whether a block reached from the data and subnode
// tree given fails its checksum. Each tree and block is read once, however
// often it is named.
func (f *File) checksumFailed(data, sub BID) (bool, error) {
	// A view with defects of its own, so that what is found is of these
	// blocks alone.
	view := &File{r: f.r, size: f.size, header: f.header, limits: f.limits, live: f.live, index: f.index,
		log: &defectLog{max: math.MaxInt}}
	failed := func() bool {
		for _, d := range view.Defects() {
			if d.Code == DefectBlockCRCMismatch {
				return true
			}
		}
		return false
	}
	type tree struct{ data, sub BID }
	stack := []tree{{data, sub}}
	met, read := map[tree]bool{}, map[BID]bool{}
	for len(stack) > 0 && !failed() {
		at := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if met[at] {
			continue
		}
		met[at] = true
		d, err := view.Data(at.data)
		if err != nil {
			return false, err
		}
		for i := range d.Blocks() {
			if id, ok := d.BlockID(i); ok && !read[id] {
				read[id] = true
				if _, err := d.Block(i); err != nil {
					return false, err
				}
			}
		}
		under, err := view.Subnodes(at.sub)
		if err != nil {
			return false, err
		}
		for _, s := range slices.Backward(under) {
			stack = append(stack, tree{s.Data, s.Sub})
		}
	}
	return failed(), nil
}
