package pst

import (
	"sync"

	"recursiveai.org/go/onemail/pst/ndb"
)

// A store can name the same blocks, subnodes, tables and messages any number
// of times, so a small file can describe far more than it holds. What is read
// is counted here, so that the cost of reading stays in proportion to the
// file. See Limits.MaxExpandedBytes, MaxWalkBytes and MaxWalkObjects.

// objectCost is what a recipient, an attachment or an embedded message counts
// for in bytes, besides what it holds.
const objectCost = 512

// spent is what one message, or one folder table, has loaded: bytes, the
// recipients, attachments and embedded messages, and the rows of a folder's
// table.
type spent struct{ bytes, objects, rows int64 }

// walk is what is left for all messages of a store together. Each message and
// folder table is counted once, however often it is read. A nil walk has no
// end.
type walk struct {
	mu                   sync.Mutex
	bytes, objects, rows int64
	counted              map[ndb.NID]spent
	// elsewhere is the folder that listed a message whose node names another
	// one as its parent.
	elsewhere map[ndb.NID]ndb.NID
}

func newWalk(l Limits, f int64, compressed bool) *walk {
	// Compressed blocks may hold many times their length.
	times := int64(16)
	if compressed {
		times = 32
	}
	rows := scaled(0, 1<<20, 1, f/16)
	if l.MaxWalkObjects < 0 {
		rows = unlimited
	}
	return &walk{bytes: scaled(l.MaxWalkBytes, 256<<20, times, f), objects: walkObjects(l, f), rows: rows,
		counted: map[ndb.NID]spent{}, elsewhere: map[ndb.NID]ndb.NID{}}
}

const unlimited = int64(^uint64(0) >> 2)

// scaled resolves a byte limit that follows the file's size when unset.
func scaled(v, least, times, size int64) int64 {
	switch {
	case v > 0:
		return v
	case v < 0:
		return unlimited
	}
	return max(least, min(size, unlimited/times)*times)
}

func walkObjects(l Limits, size int64) int64 {
	return scaled(int64(l.MaxWalkObjects), 1<<16, 1, size/64)
}

// take counts that what is read under id has now loaded total in all. Only
// what is beyond what was counted for id before is spent. It is false, and
// nothing is spent, when that is more than is left.
func (w *walk) take(id ndb.NID, total spent) bool {
	if w == nil {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	had := w.counted[id]
	bytes, objects, rows := max(total.bytes-had.bytes, 0), max(total.objects-had.objects, 0), max(total.rows-had.rows, 0)
	if bytes > w.bytes || objects > w.objects || rows > w.rows {
		return false
	}
	w.bytes, w.objects, w.rows = w.bytes-bytes, w.objects-objects, w.rows-rows
	w.counted[id] = spent{max(had.bytes, total.bytes), max(had.objects, total.objects), max(had.rows, total.rows)}
	return true
}

// forget lets what is read under id next be counted anew.
func (w *walk) forget(id ndb.NID) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.counted, id)
}

// rowsSpent reports whether no further row of the table at id can be read.
func (w *walk) rowsSpent(id ndb.NID) bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.rows == 0 && w.counted[id].rows == 0
}

// spentFor reports whether nothing more can be loaded under id than was
// already counted.
func (w *walk) spentFor(id ndb.NID) (bytes, objects bool) {
	if w == nil {
		return false, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	had := w.counted[id]
	return w.bytes == 0 && had.bytes == 0, w.objects == 0 && had.objects == 0
}

// lists reports whether folder may list the message of node id, whose parent
// is not that folder: the first folder that does may, and no other, so that
// tables sharing their rows cannot list one message without end.
func (w *walk) lists(id, folder ndb.NID) bool {
	if w == nil {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	first, ok := w.elsewhere[id]
	if !ok {
		w.elsewhere[id] = folder
	}
	return !ok || first == folder
}
