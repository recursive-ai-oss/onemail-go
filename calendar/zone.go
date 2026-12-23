package calendar

import (
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
)

// ZoneSource says where a [Zone] came from.
type ZoneSource string

// The sources.
const (
	ZoneVTimeZone ZoneSource = "vtimezone"
	ZoneUTC       ZoneSource = "utc"
	ZoneIANA      ZoneSource = "iana"
	ZoneWindows   ZoneSource = "windows-name"
)

// LocalState says how a wall-clock time maps to an instant in a zone.
type LocalState uint8

// The states.
const (
	// LocalUnique is a time that happens once.
	LocalUnique LocalState = iota
	// LocalSkipped is a time clocks jump over.
	LocalSkipped
	// LocalAmbiguous is a time that happens twice.
	LocalAmbiguous
)

// String returns "unique", "skipped" or "ambiguous".
func (s LocalState) String() string {
	switch s {
	case LocalSkipped:
		return "skipped"
	case LocalAmbiguous:
		return "ambiguous"
	}
	return "unique"
}

// Zone is a resolved time zone. A Zone from a VTIMEZONE is not safe for
// concurrent use.
type Zone struct {
	// ID is the IANA name for a zone from the database, the TZID for one from
	// a file.
	ID     string
	Source ZoneSource
	loc    *time.Location
	file   *fileZone
	// seen remembers one stretch of a single offset. Only zones that one
	// expansion owns have it, since it changes as the zone is read.
	seen *stretch
}

// stretch is the instants from lo up to hi, which share an offset.
type stretch struct{ lo, hi, offset int64 }

func (z *Zone) offsetAt(instant int64) int64 {
	if z.file != nil {
		return z.file.offsetAt(instant)
	}
	s := z.seen
	if s != nil && instant >= s.lo && instant < s.hi {
		return s.offset
	}
	t := time.Unix(instant, 0).In(z.loc)
	_, o := t.Zone()
	if s != nil {
		// Only what follows the instant is kept. Past the last transition
		// the start that ZoneBounds gives can lie before it, among times
		// with another offset.
		hi := int64(math.MaxInt64)
		if _, end := t.ZoneBounds(); !end.IsZero() {
			hi = end.Unix()
		}
		*s = stretch{lo: instant, hi: hi, offset: int64(o)}
	}
	return int64(o)
}

const day = 24 * 60 * 60

// resolve maps a wall-clock time, in seconds as if UTC, to an instant. gap is
// the length of the jump over a skipped time.
func (z *Zone) resolve(wall int64) (instant int64, state LocalState, gap int64) {
	// A day each side in one stretch of one offset leaves nothing to choose.
	// No zone is a day or more from UTC, so wall-offset is in the stretch too.
	if s := z.seen; s != nil && wall-day >= s.lo && wall+day < s.hi && s.offset > -day && s.offset < day {
		return wall - s.offset, LocalUnique, 0
	}
	before, after := z.offsetAt(wall-day), z.offsetAt(wall+day)
	var buf [3]int64
	found := buf[:0]
	offsets := [3]int64{before, after, z.offsetAt(wall)}
	for i, o := range offsets {
		if slices.Contains(offsets[:i], o) {
			continue
		}
		if t := wall - o; z.offsetAt(t) == o {
			found = append(found, t)
		}
	}
	switch len(found) {
	case 0:
		return wall - before, LocalSkipped, max(after-before, 0)
	case 1:
		return found[0], LocalUnique, 0
	}
	return slices.Min(found), LocalAmbiguous, 0
}

// UTC returns the instant of a wall-clock time, given as the date and time
// fields of wall. A skipped time is read with the offset from before the
// jump; of a repeated time the first is taken (RFC 5545 section 3.3.5).
func (z *Zone) UTC(wall time.Time) (time.Time, LocalState) {
	y, m, d := wall.Date()
	h, mi, s := wall.Clock()
	t, state, _ := z.resolve(time.Date(y, m, d, h, mi, s, 0, time.UTC).Unix())
	return time.Unix(t, 0).UTC(), state
}

// Offset returns the offset from UTC at an instant.
func (z *Zone) Offset(instant time.Time) time.Duration {
	return time.Duration(z.offsetAt(instant.Unix())) * time.Second
}

// Local returns the wall-clock time of an instant, held in time.UTC.
func (z *Zone) Local(instant time.Time) time.Time {
	return instant.UTC().Add(z.Offset(instant))
}

// Zones resolves TZID values against a calendar's VTIMEZONEs, the zone
// database and Windows names, as the package documentation says. It is not
// safe for concurrent use.
type Zones struct {
	cfg     config
	defined map[string]*cl.Component
	order   []string
	cache   map[string]*Zone
	private bool // the zones resolved here never leave one expansion
	report  report
	// steps is what the file zones of this resolver may still expand beyond
	// the reserve each has of its own.
	steps int
}

// NewZones returns a resolver with no file zones.
func NewZones(opts ...Option) *Zones { return newZones(nil, newConfig(opts)) }

// Zones returns a resolver for the calendar's TZIDs. Without options the
// resolver is made once and shared, so it sees no later VTIMEZONE edits and
// is not safe for concurrent use.
func (c *Calendar) Zones(opts ...Option) *Zones {
	if len(opts) > 0 {
		return newZones(c, newConfig(opts))
	}
	if c.zones == nil {
		c.zones = newZones(c, newConfig(nil))
	}
	return c.zones
}

func newZones(c *Calendar, cfg config) *Zones {
	z := &Zones{cfg: cfg, cache: map[string]*Zone{}, steps: zoneSteps}
	if c != nil {
		x := c.index()
		z.defined, z.order = x.zones, x.order
	}
	return z
}

// Defined returns the TZIDs the file defines.
func (z *Zones) Defined() []string { return slices.Clone(z.order) }

// Defects returns what resolving has guessed or could not find.
func (z *Zones) Defects() []item.Defect { return slices.Clone(z.report.list) }

// Resolve finds the zone a TZID names, and false when there is none.
func (z *Zones) Resolve(tzid string) (*Zone, bool) {
	zone, seen := z.cache[tzid]
	if !seen {
		zone = z.find(tzid)
		if zone == nil {
			z.report.add(DefectUnknownTimeZone, -1)
		}
		if z.private && zone != nil && zone.loc != nil && zone.loc != time.UTC {
			zone.seen = &stretch{}
		}
		z.cache[tzid] = zone
	}
	return zone, zone != nil
}

var utcNames = []string{"UTC", "Etc/UTC", "GMT", "Etc/GMT", "Z", "Zulu", "Etc/Zulu", "UCT", "Etc/UCT", "Universal", "Etc/Universal", "Greenwich", "Etc/Greenwich"}

func utcName(s string) bool {
	return slices.ContainsFunc(utcNames, func(n string) bool { return strings.EqualFold(n, s) })
}

func (z *Zones) find(tzid string) *Zone {
	if v := z.defined[tzid]; v != nil {
		if f := newFileZone(v); f != nil {
			f.spare, f.shared, f.report, f.offset = zoneReserve, &z.steps, &z.report, v.Offset()
			for _, o := range f.observances {
				for _, r := range o.rules {
					r.gen.budget = &z.steps
				}
			}
			return &Zone{ID: tzid, Source: ZoneVTimeZone, file: f}
		}
		z.report.add(DefectInvalidTimeZone, v.Offset())
		if p := v.Property("TZID-ALIAS-OF"); p != nil {
			if zone := z.named(p.Text()); zone != nil {
				return zone
			}
		}
	}
	return z.named(tzid)
}

func (z *Zones) named(name string) *Zone {
	if utcName(name) {
		return &Zone{ID: "UTC", Source: ZoneUTC, loc: time.UTC}
	}
	if z.cfg.noDatabase {
		return nil
	}
	if !z.cfg.noWindowsIDs {
		if iana, ok := IANAZone(name); ok {
			if loc := load(iana); loc != nil {
				z.report.add(DefectAmbiguousWindowsZone, -1)
				return &Zone{ID: iana, Source: ZoneWindows, loc: loc}
			}
		}
	}
	if loc := load(name); loc != nil {
		return &Zone{ID: name, Source: ZoneIANA, loc: loc}
	}
	// Some producers prefix the name, as in
	// "/softwarestudio.org/Olson_20011030_5/America/New_York".
	if strings.HasPrefix(name, "/") {
		parts := strings.Split(name[1:], "/")
		for n := min(3, len(parts)); n > 0; n-- {
			tail := strings.Join(parts[len(parts)-n:], "/")
			if loc := load(tail); loc != nil {
				z.report.add(DefectAmbiguousZoneName, -1)
				return &Zone{ID: tail, Source: ZoneIANA, loc: loc}
			}
		}
	}
	return nil
}

// load reads a zone of the database. Names that would reach the machine's own
// settings, and anything that is not shaped like a zone name, are refused.
func load(name string) *time.Location {
	if name == "" || len(name) > 64 || name[0] == '/' || name[0] == '.' || strings.Contains(name, "..") ||
		strings.EqualFold(name, "local") || strings.EqualFold(name, "localtime") || strings.EqualFold(name, "posixrules") ||
		strings.HasPrefix(name, "posix/") || strings.HasPrefix(name, "right/") {
		return nil
	}
	for _, c := range []byte(name) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_+-/", c) >= 0) {
			return nil
		}
	}
	if loc, ok := locations.Load(name); ok {
		return loc.(*time.Location)
	}
	// LoadLocation reads and parses the database on every call.
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	// Bounded, because a file system that ignores case gives every spelling
	// of a name its own entry.
	if stored.Add(1) <= maxLocations {
		locations.Store(name, loc)
	}
	return loc
}

// The zones of the database read so far, by the name asked for.
const maxLocations = 1024

var (
	locations sync.Map
	stored    atomic.Int64
)

// IANAZone returns the IANA zone CLDR gives a Windows zone name for its
// default territory, compared without letter case.
func IANAZone(windows string) (string, bool) {
	for _, z := range windowsZones {
		if strings.EqualFold(z.windows, windows) {
			return z.iana, true
		}
	}
	return "", false
}

// WindowsZone returns the Windows time zone name CLDR gives an IANA zone,
// compared without letter case. Zones share a Windows name when Windows has
// one zone for them, so IANAZone does not always give the same zone back.
func WindowsZone(iana string) (string, bool) {
	key := strings.ToLower(iana)
	i, ok := slices.BinarySearchFunc(ianaZones[:], key, func(z struct{ iana, windows string }, key string) int {
		return strings.Compare(strings.ToLower(z.iana), key)
	})
	if !ok {
		return "", false
	}
	return ianaZones[i].windows, true
}

// fileZone is a VTIMEZONE: observances, each a set of onsets.
type fileZone struct {
	observances []*observance
	// spare is the zone's own reserve of expansion steps, shared what the
	// zones of its resolver draw on beyond it.
	spare  int
	shared *int
	report *report
	offset int64
}

// step spends one expansion step, or reports that none is left.
func (f *fileZone) step() bool {
	switch {
	case f.spare > 0:
		f.spare--
	case *f.shared > 0:
		*f.shared--
	default:
		f.report.add(DefectIterationLimit, f.offset)
		return false
	}
	return true
}

type observance struct {
	from, to int64
	fixed    []int64 // onsets from DTSTART and RDATE, sorted
	rules    []*onsetRule
}

type onsetRule struct {
	gen    ruleGen
	onsets []int64
	until  int64
	count  int
	done   bool
}

// Bounds on the work a VTIMEZONE can ask for: yearly changes from 1601 to
// 9999 are fewer than maxOnsets.
const (
	maxObservances = 500
	maxZoneRules   = 100
	maxOnsets      = 20_000
	maxZoneEmpty   = 2000
	// zoneReserve covers two changes a year from 1601 past 2150. zoneSteps
	// bounds, for all the zones of one resolver together, what goes beyond:
	// a file of many costly zones would otherwise grow without bound.
	zoneReserve = 1200
	zoneSteps   = 500_000
)

func newFileZone(v *cl.Component) *fileZone {
	f := &fileZone{}
	rules := 0
	for _, x := range v.Components("") {
		if !x.Is("STANDARD") && !x.Is("DAYLIGHT") || len(f.observances) >= maxObservances {
			continue
		}
		c := &Component{Component: x}
		start := c.Start()
		from, ok1 := c.OffsetFrom()
		to, ok2 := c.OffsetTo()
		if start.IsZero() || !ok1 || !ok2 {
			continue
		}
		o := &observance{from: int64(from.Total()), to: int64(to.Total())}
		first := start.Wall.Unix()
		o.fixed = []int64{first - o.from}
		for _, d := range c.Dates() {
			o.fixed = append(o.fixed, d.Wall.Unix()-o.from)
		}
		slices.Sort(o.fixed)
		for _, p := range x.Properties("RRULE") {
			r, ok := cl.ParseRule(p.Value(), "")
			if !ok || rules >= maxZoneRules {
				continue
			}
			rules++
			or := &onsetRule{gen: newRuleGen(r, first, false, maxZoneEmpty), until: maxSecond, count: r.Count}
			if u := r.Until; !u.IsZero() {
				or.until = u.Wall.Unix()
				if u.Kind != cl.TimeUTC {
					or.until -= o.from
				}
				if u.Kind == cl.TimeDate {
					or.until += day - 1
				}
			}
			o.rules = append(o.rules, or)
		}
		f.observances = append(f.observances, o)
	}
	if len(f.observances) == 0 {
		return nil
	}
	return f
}

// last returns the latest onset at or before t.
func last(list []int64, t int64) (int64, bool) {
	i := sort.Search(len(list), func(i int) bool { return list[i] > t })
	if i == 0 {
		return 0, false
	}
	return list[i-1], true
}

func (f *fileZone) offsetAt(t int64) int64 {
	best, offset, found := int64(0), int64(0), false
	first, firstFrom := int64(0), int64(0)
	take := func(o *observance, list []int64) {
		if at, ok := last(list, t); ok && (!found || at > best) {
			best, offset, found = at, o.to, true
		}
	}
	for i, o := range f.observances {
		if i == 0 || o.fixed[0] < first {
			first, firstFrom = o.fixed[0], o.from
		}
		take(o, o.fixed)
		for _, r := range o.rules {
			r.extend(f, t, o.from)
			take(o, r.onsets)
		}
	}
	if !found {
		return firstFrom
	}
	return offset
}

// extend generates onsets until one is later than t.
func (r *onsetRule) extend(f *fileZone, t, from int64) {
	for !r.done && (len(r.onsets) == 0 || r.onsets[len(r.onsets)-1] <= t) {
		if !f.step() {
			r.done = true
			break
		}
		wall, ok := r.gen.next()
		if r.gen.exhausted {
			f.report.add(DefectIterationLimit, f.offset)
		}
		if ok && wall == r.gen.start {
			continue // DTSTART is an onset of its own and counts toward COUNT
		}
		if !ok || wall-from > r.until || len(r.onsets) >= maxOnsets || r.count > 0 && len(r.onsets)+1 >= r.count {
			r.done = true
			break
		}
		r.onsets = append(r.onsets, wall-from)
	}
}
