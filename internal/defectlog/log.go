// Package defectlog collects the defects a reader finds.
package defectlog

import (
	"slices"
	"sync"

	"recursiveai.org/go/onemail/item"
)

// Log keeps each distinct defect once, however often the same bytes are read,
// up to Max of them. It is safe for concurrent use.
type Log struct {
	Max    int
	Family item.Family // of the entry that says the list was cut

	mu   sync.Mutex
	seen map[item.Defect]struct{}
	list []item.Defect
	full bool
}

// Add records d.
func (l *Log) Add(d item.Defect) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.seen[d]; ok || l.full {
		return
	}
	if len(l.seen) >= l.Max {
		l.full = true
		l.list = append(l.list, item.Defect{Family: l.Family, Code: item.DefectLimitExceeded, Offset: -1})
		return
	}
	if l.seen == nil {
		l.seen = make(map[item.Defect]struct{})
	}
	l.seen[d] = struct{}{}
	l.list = append(l.list, d)
}

// List returns the defects in the order first added.
func (l *Log) List() []item.Defect {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.list)
}
