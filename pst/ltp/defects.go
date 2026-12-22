package ltp

import "recursiveai.org/go/onemail/item"

// Family is the defect family of everything this package reports.
const Family item.Family = "ltp"

// The defects. A defect's offset is the position in the file of the heap block
// concerned, or -1. A list cut at Limits.MaxDefects ends with
// [item.DefectLimitExceeded].
const (
	// DefectNodeNotFound: the node B-tree does not list the node asked for.
	DefectNodeNotFound item.Code = "node-not-found"
	// DefectHeapUnreadable: the node has no data.
	DefectHeapUnreadable   item.Code = "heap-unreadable"
	DefectHeapBadHeader    item.Code = "heap-bad-header"
	DefectHeapBadSignature item.Code = "heap-bad-signature"
	// DefectHeapClientSignature: the heap holds another kind of structure
	// than the one asked for.
	DefectHeapClientSignature item.Code = "heap-client-signature-mismatch"
	DefectHeapPageMapInvalid  item.Code = "heap-page-map-invalid"
	DefectHeapBlockMissing    item.Code = "heap-block-missing"
	DefectHIDInvalid          item.Code = "hid-invalid"
	DefectSubnodeMissing      item.Code = "subnode-missing"
	DefectSubnodesUnreadable  item.Code = "subnodes-unreadable"
	DefectValueUnreadable     item.Code = "value-unreadable"
	DefectBTHBadHeader        item.Code = "bth-bad-header"
	DefectBTHTooDeep          item.Code = "bth-too-deep"
	DefectBTHNodeSize         item.Code = "bth-node-size"
	DefectBTHKeyOrder         item.Code = "bth-key-order"
	DefectBTHTooManyNodes     item.Code = "bth-too-many-nodes"
	DefectPCBadShape          item.Code = "pc-bad-shape"
	DefectTCBadInfo           item.Code = "tc-bad-info"
	DefectTCBadLayout         item.Code = "tc-bad-layout"
	DefectTCRowIndexShape     item.Code = "tc-row-index-shape"
	DefectTCRowOutOfRange     item.Code = "tc-row-out-of-range"
	DefectTCCellShape         item.Code = "tc-cell-shape"
)

// defectLog keeps one defect for each thing found wrong, however often it is
// read: ref and from tell apart faults that share a code and a place.
type defectLog struct {
	max  int
	seen map[defectKey]struct{}
	list []item.Defect
	full bool
}

type defectKey struct {
	d    item.Defect
	ref  uint32
	from uint64
}

func (l *defectLog) add(d item.Defect, ref uint32, from uint64) {
	k := defectKey{d, ref, from}
	if _, ok := l.seen[k]; ok || l.full {
		return
	}
	if len(l.seen) >= l.max {
		l.full = true
		l.list = append(l.list, item.Defect{Family: Family, Code: item.DefectLimitExceeded, Offset: -1})
		return
	}
	if l.seen == nil {
		l.seen = make(map[defectKey]struct{})
	}
	l.seen[k] = struct{}{}
	l.list = append(l.list, d)
}
