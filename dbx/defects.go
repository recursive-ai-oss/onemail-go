package dbx

import (
	"slices"
	"sync"

	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of everything this package reports.
const Family item.Family = "dbx"

// The defects. A defect's offset is the position in the .dbx file of the object
// concerned, or -1, and in a [Store] its File names that file. A list cut at
// Limits.MaxDefects ends with [item.DefectLimitExceeded].
const (
	// DefectTruncatedHeader: the file is shorter than its header, so nothing
	// is read from it.
	DefectTruncatedHeader item.Code = "dbx-truncated-header"
	// DefectBadPointer: a record pointer leads outside the objects of the
	// file. The record is skipped.
	DefectBadPointer item.Code = "dbx-bad-pointer"
	// DefectBadObjectMarker: a record does not start with its own offset. It
	// is skipped.
	DefectBadObjectMarker item.Code = "dbx-bad-object-marker"
	// DefectBadTreeNode: an index node is outside the file, does not start
	// with its own offset (it is skipped), or states more entries than a node
	// holds (those it holds are read).
	DefectBadTreeNode item.Code = "dbx-bad-tree-node"
	// DefectTreeLoop: the index loops, repeats its records or is deeper than
	// Limits.MaxTreeDepth.
	DefectTreeLoop item.Code = "dbx-tree-loop"
	// DefectEntryCountMismatch: the index holds another number of records than
	// the header states. The index wins.
	DefectEntryCountMismatch item.Code = "dbx-entry-count-mismatch"
	// DefectBadIndexedInfo: a record is cut by the end of the file, has more
	// fields than it can hold, or is over Limits.MaxRecordBytes.
	DefectBadIndexedInfo item.Code = "dbx-bad-indexed-info"
	// DefectChainBroken: the message text stops at a pointer that leads to no
	// segment.
	DefectChainBroken item.Code = "dbx-chain-broken"
	// DefectChainLoop: the message text returns to a segment already read, or
	// is longer than the file can hold or Limits.MaxMessageBytes allows. It
	// is cut; a loop can repeat up to one lap of text before it is noticed.
	DefectChainLoop item.Code = "dbx-chain-loop"
	// DefectBadSegmentLength: a segment states more text than it, or the file,
	// holds.
	DefectBadSegmentLength item.Code = "dbx-bad-segment-length"
	// DefectAmbiguousDeclaredLength: the message record states another length
	// than the text has. The text wins.
	DefectAmbiguousDeclaredLength item.Code = "ambiguous-dbx-declared-length"
	// DefectAmbiguousNoMessageText: a message record points to no text, as
	// when only the headers of a news article were downloaded. The message is
	// empty.
	DefectAmbiguousNoMessageText item.Code = "ambiguous-dbx-no-message-text"
	// DefectUnlistedFile: a store holds a message file that Folders.dbx does
	// not name. It is listed as a folder of its own.
	DefectUnlistedFile item.Code = "dbx-unlisted-file"
	// DefectTextLimit: the message is cut because the messages of its file
	// together reach Limits.MaxTotalTextBytes.
	DefectTextLimit item.Code = "dbx-text-limit-exceeded"
	// DefectFolderLimit: Folders.dbx lists more folders than
	// Limits.MaxFolders.
	DefectFolderLimit item.Code = "dbx-folder-limit-exceeded"
)

func defect(code item.Code, offset int64) item.Defect {
	return item.Defect{Family: Family, Code: code, Offset: offset}
}

// defectLog collects each distinct defect once, however often the same bytes
// are read.
type defectLog struct {
	mu   sync.Mutex
	max  int
	seen map[item.Defect]struct{}
	list []item.Defect
	full bool
}

func (l *defectLog) add(d item.Defect) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.seen[d]; ok || l.full {
		return
	}
	if len(l.seen) >= l.max {
		l.full = true
		l.list = append(l.list, defect(item.DefectLimitExceeded, -1))
		return
	}
	if l.seen == nil {
		l.seen = make(map[item.Defect]struct{})
	}
	l.seen[d] = struct{}{}
	l.list = append(l.list, d)
}

func (l *defectLog) defects() []item.Defect {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.list)
}
