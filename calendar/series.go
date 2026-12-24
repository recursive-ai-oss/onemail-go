package calendar

import (
	"cmp"
	"container/heap"
	"slices"
	"strings"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
)

// maxRules bounds the RRULEs, and the EXRULEs, of one component: every one is
// walked for every instance, and RFC 5545 section 3.8.5.3 expects one.
// maxQueued bounds the instances held back to keep order, which only an
// override that moves a long series far back can reach.
const (
	maxRules  = 16
	maxQueued = 1 << 17
)

// frame is how the wall-clock times of one value map to instants.
type frame struct {
	kind cl.TimeKind
	tzid string
	zone *Zone // nil for dates, floating times and unresolved zones
}

var utcZone = &Zone{ID: "UTC", Source: ZoneUTC, loc: time.UTC}

func (r *run) frame(t cl.Time) frame {
	f := frame{kind: t.Kind, tzid: t.TZID}
	switch t.Kind {
	case cl.TimeUTC:
		f.zone = utcZone
	case cl.TimeZoned:
		if f.zone, _ = r.zones.Resolve(t.TZID); f.zone == nil {
			// No instant can be claimed, so the time is a floating one.
			f.kind, f.tzid = cl.TimeFloating, ""
		}
	}
	return f
}

func (f frame) resolve(wall int64) (instant int64, state LocalState, gap int64) {
	if f.zone == nil {
		return wall, LocalUnique, 0
	}
	return f.zone.resolve(wall)
}

func (f frame) wallAt(instant int64) int64 {
	if f.zone == nil {
		return instant
	}
	return instant + f.zone.offsetAt(instant)
}

func (f frame) time(wall int64) cl.Time {
	if f.kind == cl.TimeDate {
		wall = dayOf(wall)
	}
	return cl.Time{Kind: f.kind, TZID: f.tzid, Wall: time.Unix(wall, 0).UTC()}
}

func (f frame) utc(instant int64) time.Time {
	if f.zone == nil {
		return time.Time{}
	}
	return time.Unix(instant, 0).UTC()
}

// length is how long an instance lasts: whole days on the wall clock, then an
// exact time (RFC 5545 section 3.8.5.3).
type length struct {
	days, seconds int64
	end           frame
}

func (s *series) lengthOf(c *Component, start cl.Time, sf frame) length {
	l := length{end: sf}
	end := c.End()
	if c.Is("VTODO") {
		end = c.Due()
	}
	switch d, ok := c.Duration(); {
	case !end.IsZero() && (end.Kind == cl.TimeDate || start.Kind == cl.TimeDate):
		l.days = (dayOf(end.Wall.Unix()) - dayOf(start.Wall.Unix())) / day
	case !end.IsZero():
		l.end = s.run.frame(end)
		a, _, _ := sf.resolve(start.Wall.Unix())
		b, _, _ := l.end.resolve(end.Wall.Unix())
		l.seconds = b - a
	case ok:
		l.days, l.seconds = int64(d.Nominal()), int64(d.Exact()/time.Second)
	case start.Kind == cl.TimeDate:
		l.days = 1
	}
	return l
}

func (l length) span() int64 { return max(l.days*day+l.seconds, 0) }

// pending is an instance waiting to be given out in order.
type pending struct {
	Occurrence
	instant int64
	wall    int64
	prio    int
}

func comparePending(a, b *pending) int {
	return cmp.Or(cmp.Compare(a.instant, b.instant), cmp.Compare(a.wall, b.wall), cmp.Compare(a.prio, b.prio))
}

type pendingQueue []*pending

func (q pendingQueue) Len() int           { return len(q) }
func (q pendingQueue) Less(i, j int) bool { return comparePending(q[i], q[j]) < 0 }
func (q pendingQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *pendingQueue) Push(v any)        { *q = append(*q, v.(*pending)) }
func (q *pendingQueue) Pop() any {
	old := *q
	p := old[len(old)-1]
	*q = old[:len(old)-1]
	return p
}

// candidate is an instance as a source yields it, before exclusions.
type candidate struct {
	instant int64
	wall    int64 // in the series' frame
	gap     int64 // how far past a jump a skipped time was moved
	state   LocalState
	origin  Origin
	prio    int
	frame   *frame  // how the start is written
	local   int64   // the start on that frame's clock
	own     *length // a period's own length
}

// source yields candidates in order of instant less gap. next writes the one
// after head over it, and reports whether there was one.
type source struct {
	next func(*candidate) bool
	head candidate
	ok   bool
}

// ruleSource is one RRULE with its COUNT and UNTIL.
type ruleSource struct {
	s    *series
	gen  ruleGen
	rule cl.Rule
	left int // instances COUNT still allows
}

func (r *ruleSource) next(c *candidate) bool {
	for !r.s.run.stopped {
		if r.rule.Count > 0 && r.left <= 0 {
			break
		}
		w, ok := r.gen.next()
		if !ok {
			if r.gen.limited {
				r.s.run.x.report.add(DefectIterationLimit, r.s.offset())
			}
			if r.gen.exhausted {
				r.s.run.stop()
			}
			break
		}
		if w == r.gen.start {
			continue // DTSTART is its own instance and already counted
		}
		r.s.candidate(c, w, OriginRule, 2)
		if until := r.rule.Until; !until.IsZero() {
			u := until.Wall.Unix()
			switch {
			case until.Kind == cl.TimeDate && dayOf(w) > u,
				until.Kind == cl.TimeUTC && r.s.frame.zone != nil && c.instant > u,
				until.Kind != cl.TimeDate && (until.Kind != cl.TimeUTC || r.s.frame.zone == nil) && w > u:
				return false
			}
		}
		if c.state == LocalSkipped && r.s.run.x.cfg.skip {
			r.s.run.x.report.add(DefectAmbiguousSkippedLocalTime, r.s.offset())
			r.s.run.scanned()
			continue
		}
		r.left--
		return true
	}
	return false
}

type override struct {
	c   *Component
	rid cl.Time
	key int64
}

type future struct {
	override
	shift  int64
	length length
}

// series expands one master with its overrides, or the overrides that have no
// master.
type series struct {
	run       *run
	master    *Component
	overrides []*Component
	index     int

	start    cl.Time
	frame    frame
	length   length
	sources  []*source
	exRules  []*ruleSet
	exInst   map[int64]bool // excluded instants
	exWall   map[int64]bool
	exDay    map[int64]bool
	replaced map[int64]bool // instances an override stands for
	futures  []future
	slack    int64 // how far behind the sources a moved instance may fall

	queue       pendingQueue
	lastInstant int64
	lastWall    int64
	emitted     bool
	head        *pending
	free        []*pending // given out or dropped, to be used again
}

// ruleSet is an EXRULE, generated as far as it has been needed.
type ruleSet struct {
	run   *run
	gen   ruleGen
	left  int
	until int64
	walls []int64
	done  bool
}

func (x *ruleSet) has(wall int64) bool {
	for !x.done && !x.run.stopped && (len(x.walls) == 0 || x.walls[len(x.walls)-1] < wall) {
		// Catching up with the series is work that yields nothing.
		x.run.scanned()
		w, ok := x.gen.next()
		if !ok || w > x.until || x.left == 0 {
			x.done = true
			break
		}
		x.left--
		x.walls = append(x.walls, w)
		// Times well behind the one asked for are not asked for again.
		if len(x.walls) > 4096 && x.walls[2048] < wall-2*day {
			x.walls = append(x.walls[:0], x.walls[2048:]...)
		}
	}
	_, found := slices.BinarySearch(x.walls, wall)
	return found
}

func (s *series) offset() int64 {
	if s.master != nil {
		return s.master.Offset()
	}
	return -1
}

func (s *series) candidate(c *candidate, w int64, origin Origin, prio int) {
	*c = candidate{wall: w, origin: origin, prio: prio, frame: &s.frame, local: w}
	c.instant, c.state, c.gap = s.frame.resolve(w)
	if c.state == LocalSkipped {
		c.local = s.frame.wallAt(c.instant)
	}
}

// key is what an EXDATE or RECURRENCE-ID names: an instant when both sides have
// one, the wall-clock time otherwise.
func (s *series) key(t cl.Time) (key int64, instant bool) {
	if s.frame.zone != nil {
		if f := s.run.frame(t); f.zone != nil {
			i, _, _ := f.resolve(t.Wall.Unix())
			return i, true
		}
	}
	return t.Wall.Unix(), false
}

func (s *series) exclude() {
	s.exInst, s.exWall, s.exDay = map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
	for _, t := range s.master.ExceptionDates() {
		if (t.Kind == cl.TimeDate) != (s.start.Kind == cl.TimeDate) {
			s.run.x.report.add(DefectAmbiguousExdateType, s.offset())
			s.exDay[dayOf(t.Wall.Unix())] = true
			continue
		}
		if k, instant := s.key(t); instant {
			s.exInst[k] = true
		} else {
			s.exWall[k] = true
		}
	}
}

func (s *series) rules(name string, report bool) []cl.Rule {
	var out []cl.Rule
	for i, p := range s.master.Properties(name) {
		if i == maxRules {
			s.run.x.report.add(DefectInvalidRule, p.Offset())
			break
		}
		rule, ok := cl.ParseRule(p.Value(), s.start.TZID)
		switch {
		case !ok:
			s.run.x.report.add(DefectInvalidRule, p.Offset())
		case rule.RScale != "" && !strings.EqualFold(rule.RScale, "GREGORIAN"):
			s.run.x.report.add(DefectUnsupportedRScale, p.Offset())
		default:
			if report {
				s.check(rule, p.Offset())
			}
			out = append(out, rule)
		}
	}
	return out
}

// check reports what about a rule needs a choice.
func (s *series) check(rule cl.Rule, offset int64) {
	rep := &s.run.x.report
	isDate := s.start.Kind == cl.TimeDate
	if u := rule.Until; !u.IsZero() {
		want := s.start.Kind
		if want == cl.TimeZoned {
			want = cl.TimeUTC
		}
		got := u.Kind
		if got == cl.TimeZoned {
			got = cl.TimeFloating
		}
		if got != want {
			rep.add(DefectAmbiguousUntilType, offset)
		}
	}
	if isDate && (rule.Freq < cl.Daily || len(rule.ByHour)+len(rule.ByMinute)+len(rule.BySecond) > 0) {
		rep.add(DefectTimeRuleOnDate, offset)
	}
	if ignoresOrdinals(rule) {
		rep.add(DefectOrdinalIgnored, offset)
	}
	// The start fits its rule when the first period holds it.
	w := s.start.Wall.Unix()
	gen := newRuleGen(rule, w, isDate, 1)
	if first, ok := gen.next(); !ok || first != w {
		rep.add(DefectAmbiguousUnsynchronizedStart, offset)
	}
}

func (s *series) prepare() {
	cfg := &s.run.x.cfg
	if s.master == nil {
		if len(s.overrides) > 0 {
			s.run.x.report.add(DefectOrphanOverride, s.overrides[0].Offset())
		}
		for _, o := range s.overrides {
			s.addOverride(o, o.RecurrenceID())
		}
		return
	}
	s.start = s.master.Start()
	if s.start.IsZero() {
		s.run.x.report.add(DefectMissingStart, s.offset())
		s.master, s.overrides = nil, nil
		return
	}
	s.frame = s.run.frame(s.start)
	s.length = s.lengthOf(s.master, s.start, s.frame)
	s.exclude()
	s.applyOverrides()

	// The margin an instance can start before the window and still matter.
	margin := s.length.span() + 2*day
	for _, f := range s.futures {
		margin = max(margin, f.length.span()+max(f.shift, -f.shift)+2*day)
	}
	from := int64(0)
	if cfg.window {
		from = cfg.from.Unix() - margin
	}
	isDate := s.start.Kind == cl.TimeDate
	first := s.start.Wall.Unix()
	newGen := func(rule cl.Rule) ruleGen {
		g := newRuleGen(rule, first, isDate, cfg.limits.MaxIterationsWithoutHit)
		g.budget = &s.run.budget
		if cfg.window && rule.Count == 0 {
			g.seek(from)
		}
		return g
	}

	done := false
	s.addSource(func(c *candidate) bool {
		if done {
			return false
		}
		done = true
		s.candidate(c, first, OriginStart, 0)
		return true
	})
	for _, rule := range s.rules("RRULE", true) {
		r := &ruleSource{s: s, gen: newGen(rule), rule: rule, left: rule.Count - 1}
		s.addSource(r.next)
	}
	for _, rule := range s.rules("EXRULE", false) {
		x := &ruleSet{run: s.run, gen: newGen(rule), left: -1, until: maxSecond}
		if rule.Count > 0 {
			x.left = rule.Count
		}
		if u := rule.Until; !u.IsZero() {
			x.until = u.Wall.Unix()
			if u.Kind == cl.TimeUTC && s.frame.zone != nil {
				x.until = s.frame.wallAt(x.until)
			}
			if u.Kind == cl.TimeDate {
				x.until += day - 1
			}
		}
		s.exRules = append(s.exRules, x)
	}
	s.addDates()
}

func (s *series) addSource(next func(*candidate) bool) {
	src := &source{next: next}
	src.ok = next(&src.head)
	s.sources = append(s.sources, src)
}

// addDates makes a source of the RDATE values.
func (s *series) addDates() {
	var list []candidate
	add := func(t cl.Time, origin Origin, prio int, own *length) {
		f := s.run.frame(t)
		if s.start.Kind == cl.TimeDate || t.Kind == cl.TimeDate {
			f = s.frame
		}
		c := candidate{origin: origin, prio: prio, frame: &f, local: t.Wall.Unix(), own: own}
		c.instant, c.state, c.gap = f.resolve(c.local)
		if c.state == LocalSkipped {
			c.local = f.wallAt(c.instant)
		}
		c.wall = c.local
		if s.frame.zone != nil && f.zone != nil {
			c.wall = s.frame.wallAt(c.instant)
		}
		list = append(list, c)
	}
	for _, t := range s.master.Dates() {
		add(t, OriginDate, 3, nil)
	}
	for _, p := range s.master.Periods() {
		f := s.run.frame(p.Start)
		l := &length{end: f, days: int64(p.Duration.Nominal()), seconds: int64(p.Duration.Exact() / time.Second)}
		if !p.End.IsZero() {
			l.end = s.run.frame(p.End)
			a, _, _ := f.resolve(p.Start.Wall.Unix())
			b, _, _ := l.end.resolve(p.End.Wall.Unix())
			l.days, l.seconds = 0, b-a
		}
		add(p.Start, OriginPeriod, 1, l)
	}
	if len(list) == 0 {
		return
	}
	slices.SortStableFunc(list, func(a, b candidate) int { return cmp.Compare(a.instant-a.gap, b.instant-b.gap) })
	i := 0
	s.addSource(func(c *candidate) bool {
		if i >= len(list) {
			return false
		}
		*c = list[i]
		i++
		return true
	})
}

func (s *series) applyOverrides() {
	s.replaced = map[int64]bool{}
	by := map[int64]*Component{}
	var order []override
	for _, o := range s.overrides {
		rid := o.RecurrenceID()
		if rid.IsZero() {
			continue
		}
		k, _ := s.key(rid)
		if _, dup := by[k]; dup {
			s.run.x.report.add(DefectDuplicateOverride, o.Offset())
		} else {
			order = append(order, override{rid: rid, key: k})
		}
		by[k] = o
	}
	for _, o := range order {
		o.c = by[o.key]
		s.replaced[o.key] = true
		s.addOverride(o.c, o.rid)
		p := o.c.Property("RECURRENCE-ID")
		if v, _ := p.Param("RANGE"); !strings.EqualFold(v, "THISANDFUTURE") {
			continue
		}
		start := o.c.Start()
		if start.IsZero() {
			continue
		}
		f := s.run.frame(start)
		fu := future{override: o, shift: start.Wall.Unix() - o.rid.Wall.Unix(), length: s.lengthOf(o.c, start, f)}
		s.futures = append(s.futures, fu)
		s.slack = max(s.slack, -fu.shift+day)
	}
	slices.SortStableFunc(s.futures, func(a, b future) int { return cmp.Compare(a.key, b.key) })
}

// addOverride queues the occurrence an override states.
func (s *series) addOverride(c *Component, rid cl.Time) {
	start := c.Start()
	var f frame
	var l length
	if start.IsZero() {
		if rid.IsZero() {
			s.run.x.report.add(DefectMissingStart, c.Offset())
			return
		}
		start, f, l = rid, s.run.frame(rid), s.length
	} else {
		f = s.run.frame(start)
		l = s.lengthOf(c, start, f)
	}
	w := start.Wall.Unix()
	at, state, _ := f.resolve(w)
	s.push(c, f, at, state, w, w, l, OriginOverride, rid, 0)
}

// push queues an instance if it falls in the window. start and state are what
// local resolves to in f.
func (s *series) push(c *Component, f frame, start int64, state LocalState, wall, local int64, l length, origin Origin, rid cl.Time, prio int) {
	cfg := &s.run.x.cfg
	switch state {
	case LocalSkipped:
		s.run.x.report.add(DefectAmbiguousSkippedLocalTime, c.Offset())
		local = f.wallAt(start)
	case LocalAmbiguous:
		s.run.x.report.add(DefectAmbiguousRepeatedLocalTime, c.Offset())
	}
	// Whole days are counted on the wall clock as written, a skipped time
	// included, and the exact part from there.
	var end, endWall int64
	if l.days != 0 {
		e, _, _ := f.resolve(local + l.days*day)
		end = e + l.seconds
	} else {
		end = start + l.seconds
	}
	endFrame := l.end
	if f.kind == cl.TimeDate {
		endFrame = f
	}
	endWall = endFrame.wallAt(end)
	if cfg.window {
		from, to := cfg.from.Unix(), cfg.to.Unix()
		in := start >= from && start < to
		if !cfg.startingIn {
			in = start < to && (end > from || end == start && start >= from)
		}
		if !in {
			s.run.scanned()
			return
		}
	}
	var p *pending
	if n := len(s.free); n > 0 {
		p, s.free = s.free[n-1], s.free[:n-1]
	} else {
		p = new(pending)
	}
	// Written field by field, so that nothing this large is built and copied.
	p.instant, p.wall, p.prio = start, wall, prio
	p.Start, p.End = f.time(local), endFrame.time(endWall)
	p.StartUTC, p.EndUTC = f.utc(start), endFrame.utc(end)
	p.Origin, p.RecurrenceID, p.Component = origin, rid, c
	s.queue = append(s.queue, p)
	if len(s.queue) > 1 {
		heap.Fix(&s.queue, len(s.queue)-1)
	}
}

// consume applies the exclusions and overrides to a candidate.
func (s *series) consume(c *candidate) {
	if s.exInst[c.instant] && s.frame.zone != nil || s.exWall[c.wall] || s.exDay[dayOf(c.wall)] {
		s.run.scanned()
		return
	}
	for _, x := range s.exRules {
		if x.has(c.wall) {
			s.run.scanned()
			return
		}
	}
	if s.replaced[c.instant] && s.frame.zone != nil || s.replaced[c.wall] && s.frame.zone == nil {
		s.run.scanned()
		return
	}
	rid := c.frame.time(c.local)
	key := c.wall
	if s.frame.zone != nil {
		key = c.instant
	}
	// The last THISANDFUTURE override at or before this instance moves it.
	i, _ := slices.BinarySearchFunc(s.futures, key, func(f future, k int64) int { return cmp.Compare(f.key, k) })
	if i > 0 {
		f := s.futures[i-1]
		w := c.wall + f.shift
		at, state, _ := s.frame.resolve(w)
		s.push(f.c, s.frame, at, state, w, w, f.length, OriginFutureOverride, rid, c.prio)
		return
	}
	l := s.length
	if c.own != nil {
		l = *c.own
	}
	local, at, state := c.local, c.instant, c.state
	if c.state == LocalSkipped {
		// Resolve again from the time as written, so that push reports it.
		local -= c.gap
		at, state, _ = c.frame.resolve(local)
	}
	s.push(s.master, *c.frame, at, state, c.wall, local, l, c.origin, rid, c.prio)
}

// advance finds the series' next occurrence.
func (s *series) advance() bool {
	cfg := &s.run.x.cfg
	for !s.run.stopped {
		var src *source
		for _, x := range s.sources {
			if x.ok && (src == nil || x.head.instant-x.head.gap < src.head.instant-src.head.gap) {
				src = x
			}
		}
		// No candidate still to come starts before bound.
		bound := int64(1<<63 - 1)
		if src != nil {
			bound = src.head.instant - src.head.gap - s.slack
			if cfg.window && bound >= cfg.to.Unix() {
				src, bound = nil, 1<<63-1
				s.sources = nil
			}
		}
		if len(s.queue) > 0 && (s.queue[0].instant < bound || len(s.queue) >= maxQueued) {
			var p *pending
			if len(s.queue) == 1 {
				p, s.queue = s.queue[0], s.queue[:0]
			} else {
				p = heap.Pop(&s.queue).(*pending)
			}
			if s.emitted && p.instant == s.lastInstant && p.wall == s.lastWall && p.Origin != OriginOverride {
				s.free = append(s.free, p)
				continue // the same instance from two sources
			}
			if s.head != nil {
				// The caller was given a copy.
				s.free = append(s.free, s.head)
			}
			s.emitted, s.lastInstant, s.lastWall, s.head = true, p.instant, p.wall, p
			return true
		}
		if src == nil {
			return false
		}
		// The source moves on before the candidate is looked at: both draw on
		// the scan limit, and the order decides which instance is the last.
		c := src.head
		src.ok = src.next(&src.head)
		s.consume(&c)
	}
	return false
}
