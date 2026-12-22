package ndb

import (
	"cmp"
	"context"
	"fmt"
	"slices"
)

// Commit makes the changes the state of the file.
func (e *Editor) Commit() error { return e.CommitContext(context.Background()) }

// CommitContext is Commit, given up if ctx is done before the writing that
// cannot be interrupted begins. The changes are then still pending.
//
// The order of writing is that of MS-PST section 2.6.1: the new pages in free
// space; the header marked as having invalid allocation maps; the maps; the
// header with the new roots, which is the commit; and last the zeros over what
// was freed. Each step is made durable before the next.
//
// The changes are committed once the second header is durable. An error after
// that, in zeroing what was freed, matches [ErrCommitted]. An error from making
// that header durable does not: the file then holds the old state or the new
// one, and only reading it again tells which.
func (e *Editor) CommitContext(ctx context.Context) error {
	if err := e.usable(); err != nil {
		return err
	}
	if len(e.journal) == 0 && !e.rebuild {
		return e.Rollback()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	defer e.stopOnPanic()
	header, freed, err := e.commit()
	if err != nil {
		return e.fail(err)
	}
	if err := e.finish(header, freed); err != nil {
		return fmt.Errorf("%w: %w", ErrCommitted, e.fail(err))
	}
	return nil
}

// commit makes the new state durable. It returns the new header and what the
// new state no longer uses.
func (e *Editor) commit() (header []byte, freed []extent, err error) {
	nbt, err := e.nbt.flush()
	if err != nil {
		return nil, nil, err
	}
	bbt, err := e.bbt.flush()
	if err != nil {
		return nil, nil, err
	}
	if err := e.sync(); err != nil {
		return nil, nil, err
	}

	// The committed state, with the maps no longer to be relied on.
	old := slices.Clone(e.header)
	old[180+68] = 0
	le.PutUint32(old[40:], le.Uint32(old[40:])+1)
	seal(old)
	if err := e.write(old, 0); err != nil {
		return nil, nil, err
	}
	if err := e.sync(); err != nil {
		return nil, nil, err
	}

	// The maps of the new state.
	freed = slices.Concat(e.freed, e.stale)
	for _, x := range freed {
		m := &e.maps[(x.at-firstAMap)/rangeSize]
		slots := (x.n + slotSize - 1) / slotSize
		m.bits.clearRun(int((x.at-firstAMap)%rangeSize)/slotSize, slots)
		m.free, m.noFit, m.dirty = m.free+slots, 0, true
	}
	if e.length != e.end {
		if err := e.truncate(e.end); err != nil {
			return nil, nil, err
		}
	}
	total := uint64(0)
	for i := range e.maps {
		m := &e.maps[i]
		total += uint64(m.free) * slotSize
		if !m.dirty {
			continue
		}
		at := firstAMap + int64(i)*rangeSize
		p := make([]byte, pageSize)
		copy(p, m.bits[:])
		sealPage(p, PageAMap, BID(at), at)
		// A file cut short of a map's place has no map to write there.
		if at+pageSize > e.length {
			continue
		}
		if err := e.write(p, at); err != nil {
			return nil, nil, err
		}
		m.dirty = false
	}
	if err := e.write(e.densityList(), densityListAt); err != nil {
		return nil, nil, err
	}
	if err := e.sync(); err != nil {
		return nil, nil, err
	}

	h := slices.Clone(e.header)
	le.PutUint64(h[32:], e.nextPage)
	le.PutUint32(h[40:], le.Uint32(old[40:])+1)
	for i, v := range e.counters {
		le.PutUint32(h[44+4*i:], v)
	}
	r := h[180:252]
	le.PutUint64(r[4:], uint64(e.end))
	le.PutUint64(r[12:], uint64(firstAMap+int64(len(e.maps)-1)*rangeSize))
	le.PutUint64(r[20:], total)
	le.PutUint64(r[36:], uint64(nbt.BID))
	le.PutUint64(r[44:], uint64(nbt.Offset))
	le.PutUint64(r[52:], uint64(bbt.BID))
	le.PutUint64(r[60:], uint64(bbt.Offset))
	r[68] = 2
	h[512] = 0x80
	le.PutUint64(h[516:], uint64(MakeBID(e.nextBlock, false)))
	seal(h)
	if err := e.write(h, 0); err != nil {
		return nil, nil, err
	}
	if err := e.sync(); err != nil {
		return nil, nil, err
	}
	return h, freed, nil
}

// finish takes the committed state as the editor's own and zeroes what it freed.
func (e *Editor) finish(h []byte, freed []extent) error {
	e.header = h
	parsed, _, err := ParseHeader(h)
	if err != nil {
		return err
	}
	e.view.header = *parsed
	e.committed, e.comEnd, e.nranges, e.rebuild = e.length, e.end, len(e.maps), false
	e.journal, e.freed, e.stale = e.journal[:0], e.freed[:0], e.stale[:0]

	if e.cfg.keep || len(freed) == 0 {
		return nil
	}
	slices.SortFunc(freed, func(a, b extent) int { return cmp.Compare(a.at, b.at) })
	run := extent{}
	for _, x := range freed {
		// Blocks occupy whole slots.
		x.n = (x.n + slotSize - 1) / slotSize * slotSize
		if run.n > 0 && run.at+int64(run.n) == x.at {
			run.n += x.n
			continue
		}
		if err := e.wipe(run); err != nil {
			return err
		}
		run = x
	}
	if err := e.wipe(run); err != nil {
		return err
	}
	return e.sync()
}

// seal sets the two checksums of a header.
func seal(h []byte) {
	le.PutUint32(h[4:], CRC(0, h[8:479]))
	le.PutUint32(h[524:], CRC(0, h[8:524]))
}

// densityList lays out the list of the ranges with the most free space
// (MS-PST section 2.2.2.7.4).
func (e *Editor) densityList() []byte {
	var order []int
	for i, m := range e.maps {
		if m.free > 0 && i < 1<<20 {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(e.maps[b].free, e.maps[a].free) })
	order = order[:min(len(order), 119)]
	p := make([]byte, pageSize)
	p[0] = 1 // DFL_BACKFILL_COMPLETE
	p[1] = byte(len(order))
	le.PutUint32(p[4:], uint32(e.current))
	for n, i := range order {
		le.PutUint32(p[8+4*n:], uint32(i)|uint32(min(e.maps[i].free, 0xfff))<<20)
	}
	sealPage(p, PageDensityList, BID(e.nextPage), densityListAt)
	e.nextPage++
	return p
}

// Rollback drops everything since the last commit and leaves the file as it was
// then. Space the changes had written to is zeroed, unless freed data is kept.
func (e *Editor) Rollback() error {
	if err := e.usable(); err != nil {
		return err
	}
	defer e.stopOnPanic()
	for i := len(e.journal) - 1; i >= 0; i-- {
		if u := e.journal[i]; u.tree == nil {
			if err := e.giveBack(u.space); err != nil {
				return err
			}
		}
	}
	e.journal, e.freed, e.stale = e.journal[:0], e.freed[:0], e.stale[:0]
	e.nbt.root, e.bbt.root = nil, nil
	e.maps, e.end, e.current = e.maps[:e.nranges], e.comEnd, 0
	if e.length != e.committed {
		return e.truncate(e.committed)
	}
	return nil
}
