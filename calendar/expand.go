package calendar

import (
	"cmp"
	"container/heap"
	"iter"
	"slices"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/internal/ascii"
	"recursiveai.org/go/onemail/item"
)

// Origin says what produced an occurrence.
type Origin string

// The origins.
const (
	OriginStart          Origin = "start"           // DTSTART
	OriginRule           Origin = "rule"            // RRULE
	OriginDate           Origin = "date"            // an RDATE date or date-time
	OriginPeriod         Origin = "period"          // an RDATE period
	OriginOverride       Origin = "override"        // a component with RECURRENCE-ID
	OriginFutureOverride Origin = "future-override" // moved by RANGE=THISANDFUTURE
)

// Occurrence is one instance of an event, to-do or journal.
type Occurrence struct {
	// Start and End are written as the component writes times: a date, a
	// floating, UTC or zoned time. End is exclusive for dates.
	Start, End cl.Time
	// StartUTC and EndUTC are the instants, zero for dates, floating times and
	// zones that cannot be resolved.
	StartUTC, EndUTC time.Time
	Origin           Origin
	// RecurrenceID names the instance of the series: its original start.
	RecurrenceID cl.Time
	// Component is the master, or the override that replaces it.
	Component *Component
}

// Expansion is the occurrences of one calendar or series. It reads the
// components and never changes them.
type Expansion struct {
	source  *Calendar
	members []*Component // the events, to-dos and journals to expand
	cfg     config
	report  report
}

// Expand returns the occurrences of every event, to-do and journal: DTSTART,
// RRULE and RDATE, less EXDATE and EXRULE, with RECURRENCE-ID overrides in
// place (RFC 5545 section 3.8.5).
func (c *Calendar) Expand(opts ...Option) *Expansion {
	return &Expansion{source: c, members: c.Items(), cfg: newConfig(opts)}
}

// Expand returns the occurrences of a VCALENDAR's components, or of the series
// one event, to-do or journal belongs to.
//
// [ExpandLimits] bound each call alone. A caller that expands a file series by
// series or object by object can therefore be made to do that much work for
// each: give the calls one budget with [WithExpandBudget], or expand the whole
// file with [Calendar.Expand], which is one call.
func (c *Component) Expand(opts ...Option) *Expansion {
	x := &Expansion{source: c.Calendar(), cfg: newConfig(opts)}
	if c.Is("VCALENDAR") {
		for _, m := range c.Children() {
			if m.Is("VEVENT") || m.Is("VTODO") || m.Is("VJOURNAL") {
				x.members = append(x.members, m)
			}
		}
		return x
	}
	index := x.source.index()
	if uid := c.UID(); uid != "" {
		if list := index.series[[2]string{ascii.UpperASCII(c.Name()), uid}]; len(list) > 0 {
			x.members = x.source.wrapAll(list)
			return x
		}
	}
	if index.listed[c.Component] {
		x.members = []*Component{x.source.wrap(c.Component)}
	}
	return x
}

// Defects returns what the last run of All guessed, ignored or cut off, each
// once. It is complete when the run has ended.
func (x *Expansion) Defects() []item.Defect { return slices.Clone(x.report.list) }

// All yields the occurrences in order of their start. It never fails: what
// cannot be expanded is left out and reported by Defects. The work between two
// occurrences is bounded by the limits.
func (x *Expansion) All() iter.Seq[Occurrence] {
	return func(yield func(Occurrence) bool) {
		x.report = report{}
		run := &run{x: x, zones: newZones(x.source, x.cfg), budget: x.cfg.limits.MaxInstancesScanned}
		if b := x.cfg.shared; b != nil {
			// Each takes what it may use and returns what it does not.
			own := min(run.budget, ownInstances)
			b.mu.Lock()
			taken := min(b.left, run.budget-own)
			b.left -= taken
			b.mu.Unlock()
			run.budget = own + taken
			defer func() {
				b.mu.Lock()
				b.left += min(max(run.budget, 0), taken)
				b.mu.Unlock()
			}()
		}
		run.zones.private = true
		defer func() {
			for _, d := range run.zones.report.list {
				x.report.add(d.Code, d.Offset)
			}
		}()
		var q streamQueue
		for i, s := range run.series() {
			s.index = i
			if s.advance() {
				q = append(q, s)
			}
		}
		heap.Init(&q)
		n := 0
		for len(q) > 0 && !run.stopped {
			s := q[0]
			if n >= x.cfg.limits.MaxOccurrences {
				x.report.add(DefectOccurrenceLimit, -1)
				return
			}
			n++
			if !yield(s.head.Occurrence) {
				return
			}
			if s.advance() {
				if len(q) > 1 {
					heap.Fix(&q, 0)
				}
			} else {
				heap.Pop(&q)
			}
		}
	}
}

type run struct {
	x       *Expansion
	zones   *Zones
	budget  int
	stopped bool // the scan limit was reached
}

func (r *run) scanned() {
	if r.budget--; r.budget < 0 {
		r.stop()
	}
}

func (r *run) stop() {
	r.stopped = true
	r.x.report.add(DefectScanLimit, -1)
}

// series groups the components: a master and the overrides sharing its UID.
func (r *run) series() []*series {
	type key struct {
		parent    *cl.Component
		name, uid string
	}
	parents := r.x.source.index().parent
	keyOf := func(m *Component) key { return key{parents[m.Component], ascii.UpperASCII(m.Name()), m.UID()} }
	masters := map[key]*series{}
	var out []*series
	var overrides []*Component
	for _, m := range r.x.members {
		if m.Property("RECURRENCE-ID") != nil {
			overrides = append(overrides, m)
			continue
		}
		s := &series{run: r, master: m}
		out = append(out, s)
		if k := keyOf(m); k.uid != "" && masters[k] == nil {
			masters[k] = s
		}
	}
	var orphans *series
	for _, o := range overrides {
		if s := masters[keyOf(o)]; s != nil {
			s.overrides = append(s.overrides, o)
			continue
		}
		if orphans == nil {
			orphans = &series{run: r}
			out = append(out, orphans)
		}
		orphans.overrides = append(orphans.overrides, o)
	}
	for _, s := range out {
		s.prepare()
	}
	return out
}

type streamQueue []*series

func (q streamQueue) Len() int { return len(q) }
func (q streamQueue) Less(i, j int) bool {
	return cmp.Or(cmp.Compare(q[i].head.instant, q[j].head.instant), cmp.Compare(q[i].index, q[j].index)) < 0
}
func (q streamQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *streamQueue) Push(v any)   { *q = append(*q, v.(*series)) }
func (q *streamQueue) Pop() any {
	old := *q
	s := old[len(old)-1]
	*q = old[:len(old)-1]
	return s
}
