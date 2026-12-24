package dbx

// Recovery of messages Outlook Express deleted or lost track of. Deleting a
// message removes its entry from the index and puts each segment of its text on
// a list of freed objects, which overwrites the first four bytes of the segment
// and its length. The pointer to the next segment stays, so most of the message
// can still be read. (Layout from the oedbx format notes.)

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"io"
	"iter"
	"maps"
	"math"
	"slices"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// deletedSegments is where the header keeps the first freed message segment.
const deletedSegments = 0x48

// RecoveryFamily is the defect family of recovery.
const RecoveryFamily item.Family = "dbx-recovery"

// The defect codes of recovery.
const (
	// DefectLeadingBytesOverwritten: the message was deleted, and the first
	// four bytes of each of its segments are gone.
	DefectLeadingBytesOverwritten item.Code = "leading-bytes-overwritten"
	// DefectLastSegmentLengthUnknown: the message was deleted and the length of
	// its last segment with it. Trailing zero bytes are dropped; anything else
	// left in the segment is kept.
	DefectLastSegmentLengthUnknown item.Code = "last-segment-length-unknown"
	// DefectNotOnDeletedList: a freed segment the list of freed segments does
	// not reach was found by its header.
	DefectNotOnDeletedList item.Code = "not-on-deleted-list"
	// DefectFreeListBroken: the list of freed segments leads somewhere that is
	// no freed segment, and was not followed further.
	DefectFreeListBroken item.Code = "free-list-broken"
	// DefectChainContinuesIntoOtherObject, DefectChainLoopOrShared and
	// DefectChainEndsAtBadPointer: the message is cut where its next segment
	// is one in use, one already used, or no segment at all.
	DefectChainContinuesIntoOtherObject item.Code = "chain-continues-into-other-object"
	DefectChainLoopOrShared             item.Code = "chain-loop-or-shared"
	DefectChainEndsAtBadPointer         item.Code = "chain-ends-at-bad-pointer"
	// DefectStartNotConfirmed: the segments form a loop, so where the message
	// starts is a guess.
	DefectStartNotConfirmed item.Code = "start-not-confirmed"
	// DefectSegmentOverwritten: a newer object, or the end of the file, lies
	// over part of a segment, whose text is cut there.
	DefectSegmentOverwritten item.Code = "segment-overwritten"
	// DefectDuplicateOfLive: the text is that of a message still in the store.
	DefectDuplicateOfLive item.Code = "duplicate-of-live"
	// DefectRecoveryLimit: more was there than [WithMaxMessages],
	// Limits.MaxSegments or Limits.MaxMessageBytes allows.
	DefectRecoveryLimit item.Code = "recovery-limit-exceeded"
)

// RecoveryOption configures [File.Recover] and [Folder.Recover].
type RecoveryOption func(*recoveryConfig)

type recoveryConfig struct {
	duplicates bool
	max        int
}

// WithDuplicates also returns orphaned text that is byte for byte that of a
// message still in the store, marked [DefectDuplicateOfLive].
func WithDuplicates() RecoveryOption { return func(c *recoveryConfig) { c.duplicates = true } }

// WithMaxMessages bounds the messages returned. The default is 1,000,000; zero
// keeps it and a negative number removes it.
func WithMaxMessages(n int) RecoveryOption {
	return func(c *recoveryConfig) {
		if n != 0 {
			c.max = n
		}
	}
}

// Recovered is what is left of a message the store no longer lists. It is
// [item.Content]: the bytes that could be read, with nothing put in place of
// those that could not. Its parts can be read while its File is open; one from
// a [Folder] opens the file each time.
//
// Its Status is free-space for a deleted message, orphaned for one that is
// whole and that nothing points to, and partial where its chain of segments is
// cut. Nothing records where a message starts, so when the first segments of
// one have been overwritten, what is left reads as a message of its own.
type Recovered struct {
	*item.Recovery
	// Folder is the path of the folder in a [Store]; nil from a [File].
	Folder []string
	// Position is the message's place in the recovery, from 0.
	Position int
	// Segments are the file positions of the segments, in the order of the
	// text, and SegmentRanges the text each of them gave.
	Segments      []int64
	SegmentRanges []item.Range

	open func() (*source, io.Closer, error)
}

// Open returns a reader of the recovered bytes. Close it when done.
func (r *Recovered) Open() (io.ReadCloser, error) {
	src, closer, err := r.open()
	if err != nil {
		return nil, err
	}
	return &rangeReader{r: src.r, rest: r.SegmentRanges, closer: closer}, nil
}

// Size returns the number of recovered bytes.
func (r *Recovered) Size() (int64, error) {
	var n int64
	for _, s := range r.SegmentRanges {
		n += s.Length
	}
	return n, nil
}

// Raw returns the recovered bytes.
func (r *Recovered) Raw() ([]byte, error) {
	in, err := r.Open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	size, _ := r.Size()
	data := make([]byte, size)
	if _, err := io.ReadFull(in, data); err != nil {
		return nil, err
	}
	return data, nil
}

// Item parses the recovered bytes as a message. Its provenance carries the
// Recovery, and its Defects begin with those of the recovery. A deleted message
// has lost the first bytes of its header, so its first field may not parse.
// opts are passed to [eml.Parse].
func (r *Recovered) Item(opts ...eml.Option) (*eml.Message, error) {
	data, err := r.Raw()
	if err != nil {
		return nil, err
	}
	all := []eml.Option{eml.WithProvenance(item.Provenance{
		Format: item.FormatDBX, Folder: slices.Clone(r.Folder), Offset: -1, Length: -1,
		Index: int64(r.Position), Recovery: r.Recovery,
	}), eml.WithDefects(r.Defects...)}
	return eml.Parse(data, append(all, opts...)...)
}

// rangeReader reads ranges of a file one after another.
type rangeReader struct {
	r      io.ReaderAt
	rest   []item.Range
	done   int64 // bytes read of the first range
	closer io.Closer
}

func (r *rangeReader) Read(p []byte) (int, error) {
	for len(r.rest) > 0 && r.done == r.rest[0].Length {
		r.rest, r.done = r.rest[1:], 0
	}
	if len(r.rest) == 0 {
		return 0, io.EOF
	}
	p = p[:min(int64(len(p)), r.rest[0].Length-r.done)]
	n, err := r.r.ReadAt(p, r.rest[0].Offset+r.done)
	r.done += int64(n)
	switch {
	case n == len(p):
		err = nil
	case err == nil || err == io.EOF:
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// Close closes the file if the reader opened it.
func (r *rangeReader) Close() error {
	if r.closer == nil {
		return nil
	}
	return r.closer.Close()
}

// Recover looks for messages a message database no longer lists: deleted ones,
// by the store's list of freed segments and by their headers, and whole ones
// nothing points to. It never returns a message [File.Messages] lists, and
// takes no byte of one. Messages come in the order of their first segment in
// the file.
//
// The whole file is read before the first message is returned. Other kinds of
// file have nothing to recover. An error is an I/O failure and ends the
// sequence; damage is in the messages' Defects and in [File.Defects].
func (f *File) Recover(opts ...RecoveryOption) iter.Seq2[*Recovered, error] {
	return func(yield func(*Recovered, error) bool) {
		if f.kind != KindMessages {
			return
		}
		src := f.src
		open := func() (*source, io.Closer, error) { return &src, nil, nil }
		recoverFrom(&src, opts, func(r *Recovered) bool {
			r.open = open
			return yield(r, nil)
		}, func(err error) { yield(nil, err) })
	}
}

// Recover is [File.Recover] on the folder's message file.
func (f *Folder) Recover(opts ...RecoveryOption) iter.Seq2[*Recovered, error] {
	return func(yield func(*Recovered, error) bool) {
		if f.file == "" {
			return
		}
		s, name := f.store, f.file
		src, closer, err := s.open(name)
		if err != nil {
			yield(nil, err)
			return
		}
		defer closer.Close()
		var head [8]byte
		n := min(max(src.size, 0), int64(len(head)))
		if err := src.read(head[:n], 0); err != nil {
			yield(nil, err)
			return
		}
		if Detect(head[:n]) != KindMessages {
			return
		}
		recoverFrom(src, opts, func(r *Recovered) bool {
			r.Folder = f.Path
			r.open = func() (*source, io.Closer, error) { return s.open(name) }
			return yield(r, nil)
		}, func(err error) { yield(nil, err) })
	}
}

// found is a segment nothing live accounts for.
type found struct {
	at, next, nextDeleted int64
	// end is where its space stops: at its full size, at the next object found
	// inside it or at the end of the file.
	end            int64
	length         int // of the text, for a segment still in use
	freed          bool
	listed, used   bool
	pointedAt, cut bool
}

// live is what the ordinary reader reaches.
type live struct {
	spans    []item.Range // sorted and merged
	segments map[int64]bool
	texts    map[[sha256.Size]byte]bool
}

func (l *live) covers(at int64) bool {
	i, ok := slices.BinarySearchFunc(l.spans, at, func(r item.Range, at int64) int { return cmp.Compare(r.Offset, at) })
	return ok || i > 0 && at < l.spans[i-1].Offset+l.spans[i-1].Length
}

// survey walks the index and the text of every message it lists. It reports
// nothing: that is for reading them.
func survey(src *source) (*live, error) {
	quiet := *src
	quiet.log = &defectLog{max: src.limits.MaxDefects}
	// Recovery gives each segment to one message of its own accord.
	quiet.texts = nil
	// All of a live message is live, however much of it a reader is given.
	quiet.limits.MaxMessageBytes = math.MaxInt64
	l := &live{segments: map[int64]bool{}, texts: map[[sha256.Size]byte]bool{}}
	var failed error
	quiet.onNode = func(at int64) {
		l.spans = append(l.spans, item.Range{Offset: at, Length: nodeSize})
	}
	err := quiet.walk(func(r *Record) bool {
		l.spans = append(l.spans, item.Range{Offset: r.Offset, Length: recordHeader + int64(len(r.entries)+len(r.data))})
		m := message(r, 0)
		if m.TextOffset == 0 {
			return true
		}
		c := newChain(&quiet, m.TextOffset, -1, r.Offset)
		h := sha256.New()
		for {
			at := c.next
			// A segment two messages share is followed once, so that the
			// work stays in proportion to the file.
			if l.segments[at] {
				return true
			}
			text, err := c.step()
			if err == io.EOF {
				break
			}
			if err != nil {
				failed = err
				return false
			}
			l.segments[at] = true
			l.spans = append(l.spans, item.Range{Offset: at, Length: segmentSize})
			h.Write(text)
		}
		l.texts[[sha256.Size]byte(h.Sum(nil))] = true
		return true
	})
	l.spans = merge(l.spans)
	return l, cmp.Or(err, failed)
}

// merge sorts ranges, drops empty ones and joins those that touch.
func merge(list []item.Range) []item.Range {
	slices.SortFunc(list, func(a, b item.Range) int { return cmp.Compare(a.Offset, b.Offset) })
	out := list[:0]
	for _, r := range list {
		if r.Length <= 0 {
			continue
		}
		if n := len(out); n > 0 && r.Offset <= out[n-1].Offset+out[n-1].Length {
			out[n-1].Length = max(out[n-1].Length, r.Offset+r.Length-out[n-1].Offset)
			continue
		}
		out = append(out, r)
	}
	return out
}

// scan looks at every aligned position for a segment. Every object of a file
// starts with its own position, so such a word also ends the segment before it.
func scan(src *source, l *live) (map[int64]*found, error) {
	const block = 64 << 10
	segments := map[int64]*found{}
	var last *found
	buf := make([]byte, block+segmentHeader+4)
	for base := int64(headerSize); base < src.size; base += block {
		b := buf[:min(int64(len(buf)), src.size-base)]
		if err := src.read(b, base); err != nil {
			return nil, err
		}
		for i := 0; i < block && i+4 <= len(b); i += 4 {
			at := base + int64(i)
			if int64(le.Uint32(b[i:])) != at {
				continue
			}
			if last != nil && at > last.at && at < last.end {
				last.end, last.cut = at, true
			}
			if len(b)-i < segmentHeader || l.covers(at) {
				continue
			}
			seg, ok := ParseSegment(b[i:], at)
			if !ok || !seg.Deleted && (seg.TextLength == 0 || le.Uint32(b[i+8:]) > segmentText) {
				continue
			}
			if len(segments) >= src.limits.MaxSegments {
				src.log.add(recoveryDefect(DefectRecoveryLimit, at, src.name))
				return segments, nil
			}
			last = &found{at: at, next: seg.Next, nextDeleted: seg.NextDeleted, end: at + segmentSize,
				length: seg.TextLength, freed: seg.Deleted}
			segments[at] = last
		}
	}
	if last != nil && last.end > src.size {
		last.end, last.cut = src.size, true
	}
	return segments, nil
}

func recoveryDefect(code item.Code, offset int64, name string) item.Defect {
	return item.Defect{Family: RecoveryFamily, Code: code, Offset: offset, File: name}
}

// deletedList marks the freed segments the header's list reaches. It reports
// false when the list leads somewhere else.
func deletedList(src *source, segments map[int64]*found) (bool, error) {
	var head [4]byte
	if src.size < headerSize {
		return true, nil
	}
	if err := src.read(head[:], deletedSegments); err != nil {
		return false, err
	}
	for at := int64(le.Uint32(head[:])); at != 0; {
		s := segments[at]
		if s == nil || !s.freed || s.listed {
			src.log.add(recoveryDefect(DefectFreeListBroken, at, src.name))
			return false, nil
		}
		s.listed = true
		at = s.nextDeleted
	}
	return true, nil
}

// follow joins the segments from first and says why the chain stops.
func follow(first *found, segments map[int64]*found, l *live) (chain []*found, stop item.Code) {
	for s := first; ; {
		s.used = true
		chain = append(chain, s)
		if s.next == 0 {
			return chain, ""
		}
		n := segments[s.next]
		switch {
		case l.covers(s.next) || n != nil && n.freed != s.freed:
			return chain, DefectChainContinuesIntoOtherObject
		case n == nil:
			return chain, DefectChainEndsAtBadPointer
		case n.used:
			return chain, DefectChainLoopOrShared
		}
		s = n
	}
}

func recoverFrom(src *source, opts []RecoveryOption, yield func(*Recovered) bool, fail func(error)) {
	cfg := recoveryConfig{max: 1_000_000}
	for _, o := range opts {
		o(&cfg)
	}
	l, err := survey(src)
	if err != nil {
		fail(err)
		return
	}
	segments, err := scan(src, l)
	if err != nil {
		fail(err)
		return
	}
	sound, err := deletedList(src, segments)
	if err != nil {
		fail(err)
		return
	}

	order := slices.Sorted(maps.Keys(segments))
	for _, at := range order {
		s := segments[at]
		if n := segments[s.next]; n != nil && n != s && n.freed == s.freed {
			n.pointedAt = true
		}
	}
	type run struct {
		chain []*found
		stop  item.Code
		loop  bool
	}
	var runs []run
	// First the segments nothing points to, then what is left, which is loops.
	for _, loops := range []bool{false, true} {
		for _, at := range order {
			if s := segments[at]; !s.used && (loops || !s.pointedAt) {
				chain, stop := follow(s, segments, l)
				runs = append(runs, run{chain, stop, loops})
			}
		}
	}
	slices.SortFunc(runs, func(a, b run) int { return cmp.Compare(a.chain[0].at, b.chain[0].at) })

	position := 0
	for _, run := range runs {
		r, err := assemble(src, run.chain, run.stop, run.loop, sound)
		if err != nil {
			fail(err)
			return
		}
		if !run.chain[0].freed && len(l.texts) > 0 {
			same, err := duplicate(src, r, l)
			if err != nil {
				fail(err)
				return
			}
			if same {
				if !cfg.duplicates {
					continue
				}
				r.Defects = append(r.Defects, recoveryDefect(DefectDuplicateOfLive, r.Segments[0], src.name))
			}
		}
		if cfg.max >= 0 && position >= cfg.max {
			src.log.add(recoveryDefect(DefectRecoveryLimit, r.Segments[0], src.name))
			return
		}
		r.Position = position
		position++
		if !yield(r) {
			return
		}
	}
}

func duplicate(src *source, r *Recovered, l *live) (bool, error) {
	h := sha256.New()
	if _, err := io.Copy(h, &rangeReader{r: src.r, rest: r.SegmentRanges}); err != nil {
		return false, err
	}
	return l.texts[[sha256.Size]byte(h.Sum(nil))], nil
}

// assemble makes the message of a chain: the text of each segment and what of
// it is lost.
func assemble(src *source, chain []*found, stop item.Code, loop, listSound bool) (*Recovered, error) {
	first := chain[0]
	rec := &item.Recovery{Status: item.RecoveredOrphaned, Reason: "text that no message points to"}
	if first.freed {
		rec.Status, rec.Reason = item.RecoveredFreeSpace, "a deleted message"
	}
	r := &Recovered{Recovery: rec}
	seen := map[item.Code]bool{}
	note := func(code item.Code, at int64) {
		if !seen[code] {
			seen[code] = true
			rec.Defects = append(rec.Defects, recoveryDefect(code, at, src.name))
		}
	}
	partial := false
	var total int64
	for i, s := range chain {
		start, n := s.at+segmentHeader, int64(s.length)
		if s.freed {
			note(DefectLeadingBytesOverwritten, s.at)
			start += 4
			n = freedBody
			rec.Lost = append(rec.Lost, item.Range{Offset: s.at + segmentHeader, Length: max(0, min(4, s.end-s.at-segmentHeader))})
			if !s.listed {
				note(DefectNotOnDeletedList, s.at)
				if !listSound {
					note(DefectFreeListBroken, s.at)
				}
			} else if !listSound {
				note(DefectFreeListBroken, s.at)
			}
		}
		// What a newer object or the end of the file has taken. A freed last
		// segment does not say how long its text was, so only a segment known
		// to be full, or longer than its space, is known to have lost some.
		if held := max(0, s.end-start); n > held {
			if !s.freed || s.cut {
				note(DefectSegmentOverwritten, s.at)
				partial = true
				if s.end < src.size {
					rec.Lost = append(rec.Lost, item.Range{Offset: s.end, Length: min(n-held, src.size-s.end)})
				}
			}
			n = held
		}
		if s.freed && i == len(chain)-1 && s.next == 0 {
			note(DefectLastSegmentLengthUnknown, s.at)
			var b [freedBody]byte
			if err := src.read(b[:n], min(start, src.size)); err != nil {
				return nil, err
			}
			n = int64(len(bytes.TrimRight(b[:n], "\x00")))
		}
		if total+n > src.limits.MaxMessageBytes {
			n = src.limits.MaxMessageBytes - total
			note(DefectRecoveryLimit, s.at)
			partial = true
		}
		total += n
		r.Segments = append(r.Segments, s.at)
		r.SegmentRanges = append(r.SegmentRanges, item.Range{Offset: min(start, src.size), Length: n})
	}
	if stop != "" {
		note(stop, chain[len(chain)-1].at)
		partial = true
	}
	if loop {
		note(DefectStartNotConfirmed, first.at)
		partial = true
	}
	if partial {
		rec.Status, rec.Reason = item.RecoveredPartial, rec.Reason+"; part of it is missing"
	}
	rec.Ranges = merge(slices.Clone(r.SegmentRanges))
	rec.Lost = merge(rec.Lost)
	return r, nil
}
