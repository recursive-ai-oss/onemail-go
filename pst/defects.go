package pst

import (
	"sync"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst/ndb"
)

// Family is the defect family of everything this package reports.
const Family item.Family = "pst"

// The defects. They have no offset. Those of the layers below are reported in
// their own families beside these.
const (
	// DefectNodeNotFound: a folder, message, table, attachment or the name map
	// is listed or needed and the node or subnode is not there. It is left out.
	DefectNodeNotFound item.Code = "node-missing"
	// DefectContextUnreadable: a node holds no usable properties or table.
	DefectContextUnreadable item.Code = "context-unreadable"
	// DefectValueUnreadable: a property is left out because its value cannot be
	// read, or is longer than the value limit.
	DefectValueUnreadable item.Code = "value-unreadable"
	// DefectLowerLayerDefect: the list and table layer found damage in an
	// object; its own defects say what.
	DefectLowerLayerDefect item.Code = "lower-layer-defect"
	// DefectFolderLoop: a folder is listed twice. It is read once.
	DefectFolderLoop item.Code = "folder-loop"
	// DefectRowIDMismatch: an attachment table's rows and the message's
	// attachments do not have the same identifiers. The attachments are kept.
	DefectRowIDMismatch item.Code = "row-id-mismatch"
	// DefectDuplicateListing: a table names a message or an attachment that
	// it or another folder has listed already. It is read once.
	DefectDuplicateListing item.Code = "duplicate-listing"
	// DefectLimitReached: something beyond a limit was left out.
	DefectLimitReached item.Code = "limit-reached"
	// DefectEmbeddingTooDeep: an embedded message is beyond the depth limit, or
	// holds itself. It is not read.
	DefectEmbeddingTooDeep item.Code = "embedding-too-deep"
	// DefectAmbiguousAttachmentTableMissing: a message has attachments and no
	// table of them. Those found are used.
	DefectAmbiguousAttachmentTableMissing item.Code = "ambiguous-attachment-table-missing"
	// DefectAmbiguousObjectReference: an embedded message is referred to by a
	// bare subnode identifier and not the structure of MS-PST section 2.3.3.5.
	DefectAmbiguousObjectReference item.Code = "ambiguous-object-reference"
	// DefectMembershipMismatch: a message or folder and the tables of the
	// folders disagree about where it is. Only an [Editor] looks for this.
	DefectMembershipMismatch item.Code = "membership-mismatch"
)

func defect(code item.Code) item.Defect {
	return item.Defect{Family: Family, Code: code, Offset: -1}
}

// place is a defect at one node or subnode, so that the same fault in two
// places counts twice and one place read twice counts once.
type place struct {
	d         item.Defect
	node, sub ndb.NID
}

type defectLog struct {
	max int

	mu      sync.Mutex
	seen    map[place]bool
	list    []item.Defect
	dropped int
}

func (l *defectLog) add(d item.Defect, node, sub ndb.NID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := place{d, node, sub}
	if l.seen[p] {
		return
	}
	if l.seen == nil {
		l.seen = make(map[place]bool)
	}
	// The places of dropped defects are remembered up to a second lot of max,
	// so that reading twice does not count them twice.
	if len(l.seen)/2 < l.max {
		l.seen[p] = true
	}
	if len(l.list) < l.max {
		l.list = append(l.list, d)
	} else {
		l.dropped++
	}
}

func (l *defectLog) report() (list []item.Defect, dropped int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	list = append(list, l.list...)
	if l.dropped > 0 {
		list = append(list, defect(item.DefectLimitExceeded))
	}
	return list, l.dropped
}
