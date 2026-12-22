package imap

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
)

// SeqSet is a set of message sequence numbers or UIDs (RFC 9051 section 9,
// sequence-set). Which of the two it holds depends on the command it is used
// in. The zero value is empty, which no command accepts.
type SeqSet struct {
	ranges []seqRange
	bad    bool // built from the number 0
	uid    bool
}

// seqRange is one element of a set; 0 stands for "*".
type seqRange struct{ first, last uint32 }

func (r seqRange) append(b []byte) []byte {
	b = appendSeq(b, r.first)
	if r.first != r.last {
		b = appendSeq(append(b, ':'), r.last)
	}
	return b
}

func appendSeq(b []byte, n uint32) []byte {
	if n == 0 {
		return append(b, '*')
	}
	return strconv.AppendUint(b, uint64(n), 10)
}

// UID returns the set marked as holding unique identifiers, so that a Client
// uses the UID form of a command for it.
func (s SeqSet) UID() SeqSet {
	s.uid = true
	return s
}

// IsUID reports whether the set holds unique identifiers.
func (s SeqSet) IsUID() bool { return s.uid }

// UIDs is the set of the given unique identifiers.
func UIDs(uids ...uint32) SeqSet { return SeqNums(uids...).UID() }

// SeqAll is "1:*", every message.
func SeqAll() SeqSet { return SeqSet{ranges: []seqRange{{1, 0}}} }

// SeqLast is "*", the last message of the mailbox.
func SeqLast() SeqSet { return SeqSet{ranges: []seqRange{{0, 0}}} }

// SeqFrom is "first:*". A first of 0 makes a set that commands refuse, as does
// any other constructor given 0: no message has that number.
func SeqFrom(first uint32) SeqSet {
	return SeqSet{ranges: []seqRange{{first, 0}}, bad: first == 0}
}

// SeqRange is "first:last"; the order of the two does not matter.
func SeqRange(first, last uint32) SeqSet {
	return SeqSet{ranges: []seqRange{{first, last}}, bad: first == 0 || last == 0}
}

// SeqNums is the set of the given numbers, sorted, with runs written as ranges.
func SeqNums(nums ...uint32) SeqSet {
	sorted := slices.Clone(nums)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	var s SeqSet
	for _, n := range sorted {
		if n == 0 {
			s.bad = true
			continue
		}
		if k := len(s.ranges); k > 0 && s.ranges[k-1].last == n-1 {
			s.ranges[k-1].last = n
		} else {
			s.ranges = append(s.ranges, seqRange{n, n})
		}
	}
	return s
}

// ParseSeqSet reads the sequence-set syntax, such as "2,4:7,9,12:*". The
// numbers must be from 1 to 4294967295. The error matches ErrArgument.
func ParseSeqSet(text string) (SeqSet, error) {
	var s SeqSet
	number := func(t string) (uint32, bool) {
		if t == "*" {
			return 0, true
		}
		if t == "" || t[0] < '1' || t[0] > '9' {
			return 0, false
		}
		n, err := strconv.ParseUint(t, 10, 32)
		return uint32(n), err == nil
	}
	for more := true; more; {
		var elem string
		elem, text, more = strings.Cut(text, ",")
		a, b, ranged := strings.Cut(elem, ":")
		first, ok := number(a)
		last := first
		if ok && ranged {
			last, ok = number(b)
		}
		if !ok {
			return SeqSet{}, argumentError("not a sequence set")
		}
		s.ranges = append(s.ranges, seqRange{first, last})
	}
	return s, nil
}

// IsEmpty reports whether the set holds nothing.
func (s SeqSet) IsEmpty() bool { return len(s.ranges) == 0 }

func (s SeqSet) valid() bool { return !s.bad && len(s.ranges) > 0 }

// String returns the set as it is sent, or "" for an empty or invalid set.
func (s SeqSet) String() string {
	if !s.valid() {
		return ""
	}
	var b []byte
	for i, r := range s.ranges {
		if i > 0 {
			b = append(b, ',')
		}
		b = r.append(b)
	}
	return string(b)
}

// sorted returns the ranges as ascending, disjoint [first, last] pairs, with
// star in the place of "*". With a star of 0 the elements that use it are left
// out.
func (s SeqSet) sorted(star uint32) []seqRange {
	out := make([]seqRange, 0, len(s.ranges))
	for _, r := range s.ranges {
		if r.first == 0 {
			r.first = star
		}
		if r.last == 0 {
			r.last = star
		}
		if r.first > r.last {
			r.first, r.last = r.last, r.first
		}
		if r.first == 0 {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b seqRange) int { return cmp.Compare(a.first, b.first) })
	n := 0
	for _, r := range out {
		if n > 0 && uint64(r.first) <= uint64(out[n-1].last)+1 {
			out[n-1].last = max(out[n-1].last, r.last)
			continue
		}
		out[n] = r
		n++
	}
	return out[:n]
}

// Count returns how many numbers the set holds, star standing for "*". When
// the number "*" stands for is not known, pass 0: elements that use it are then
// left out.
func (s SeqSet) Count(star uint32) uint64 {
	var n uint64
	for _, r := range s.sorted(star) {
		n += uint64(r.last) - uint64(r.first) + 1
	}
	return n
}

// Numbers expands the set, ascending and without repeats, with star standing
// for "*". At most max numbers are returned: 0 means 1,048,576, and a negative
// max removes the cap, which lets a short set from a server ask for gigabytes.
func (s SeqSet) Numbers(star uint32, max int) []uint32 {
	max = limit(max, 1<<20, math.MaxInt)
	var out []uint32
	for _, r := range s.sorted(star) {
		for n := uint64(r.first); n <= uint64(r.last); n++ {
			if len(out) >= max {
				return out
			}
			out = append(out, uint32(n))
		}
	}
	return out
}
