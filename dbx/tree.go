package dbx

import (
	"errors"
	"io"
)

// source is one open .dbx file.
type source struct {
	r      io.ReaderAt
	size   int64
	limits Limits
	log    *defectLog
	name   string // the file's name within a store, "" for a single file
	// texts holds what is left of Limits.MaxTotalTextBytes; nil for none.
	texts *textBudget
	// onNode, when not nil, is told of each index node walked.
	onNode func(at int64)
}

// read fills b from the file at off. The caller has checked the range against
// the size, so running out of input is an I/O error.
func (s *source) read(b []byte, off int64) error {
	n, err := s.r.ReadAt(b, off)
	if n == len(b) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// inObjects reports whether an object of at least n bytes can start at off.
func (s *source) inObjects(off, n int64) bool {
	return off >= headerSize && off <= s.size-n
}

// node is one level of a walk through the index.
type node struct {
	at    int64
	b     [nodeSize]byte
	count int
	next  int // -1: the left child is still to be visited
}

// walk calls yield with each record of the main index, in index order, until it
// returns false. It returns only I/O errors.
//
// The index is a B-tree: a node's left child, then each of its records followed
// by that record's child. The walk keeps its own stack and bounds the nodes and
// record bytes it reads by the size of the file, which any sound index fits.
func (s *source) walk(yield func(*Record) bool) error {
	if s.size < headerSize {
		return nil // reported when the file was opened
	}
	var header [headerRoot + 4]byte
	if err := s.read(header[:], 0); err != nil {
		return err
	}
	var (
		stack   []*node
		open    = map[int64]bool{} // the nodes on the stack
		visits  = s.size/nodeSize + 1
		records int64 // bytes of records read
		entries int64
		whole   = true
	)
	push := func(at int64) error {
		switch {
		case at == 0:
		case !s.inObjects(at, nodeSize):
			s.report(DefectBadTreeNode, at)
		case open[at] || len(stack) >= s.limits.MaxTreeDepth:
			s.report(DefectTreeLoop, at)
		case visits == 0:
			s.report(DefectTreeLoop, at)
			whole = false
		default:
			visits--
			n := &node{at: at, next: -1}
			if err := s.read(n.b[:], at); err != nil {
				return err
			}
			if !marked(n.b[:], at) {
				s.report(DefectBadTreeNode, at)
				break
			}
			n.count = int(n.b[0x11])
			if n.count > nodeEntries {
				s.report(DefectBadTreeNode, at)
				n.count = nodeEntries
			}
			if s.onNode != nil {
				s.onNode(at)
			}
			stack = append(stack, n)
			open[at] = true
		}
		return nil
	}
	if err := push(int64(le.Uint32(header[headerRoot:]))); err != nil {
		return err
	}
	for len(stack) > 0 && whole {
		n := stack[len(stack)-1]
		if n.next < 0 {
			n.next = 0
			if err := push(int64(le.Uint32(n.b[8:]))); err != nil {
				return err
			}
			continue
		}
		if n.next >= n.count {
			stack = stack[:len(stack)-1]
			delete(open, n.at)
			continue
		}
		e := n.b[nodeHeader+n.next*nodeEntry:]
		n.next++
		entries++
		at, child := int64(le.Uint32(e)), int64(le.Uint32(e[4:]))
		r, err := s.record(at)
		if err != nil {
			return err
		}
		if r != nil {
			records += int64(recordHeader + len(r.entries) + len(r.data))
			if records > s.size {
				s.report(DefectTreeLoop, at)
				return nil
			}
			if !yield(r) {
				return nil
			}
		}
		if err := push(child); err != nil {
			return err
		}
	}
	if whole && entries != int64(le.Uint32(header[headerEntries:])) {
		s.report(DefectEntryCountMismatch, headerEntries)
	}
	return nil
}

// record reads the record at off, or returns nil after reporting why not.
func (s *source) record(off int64) (*Record, error) {
	if !s.inObjects(off, recordHeader) {
		s.report(DefectBadPointer, off)
		return nil, nil
	}
	var head [recordHeader]byte
	if err := s.read(head[:], off); err != nil {
		return nil, err
	}
	if !marked(head[:], off) {
		s.report(DefectBadObjectMarker, off)
		return nil, nil
	}
	length := int64(le.Uint32(head[4:]))
	if length > int64(s.limits.MaxRecordBytes) {
		s.report(DefectBadIndexedInfo, off)
		return nil, nil
	}
	body := make([]byte, min(length, s.size-off-recordHeader))
	if err := s.read(body, off+recordHeader); err != nil {
		return nil, err
	}
	r := newRecord(head[:], body, length, off)
	for i := range r.Defects {
		r.Defects[i].File = s.name
		s.log.add(r.Defects[i])
	}
	return r, nil
}
