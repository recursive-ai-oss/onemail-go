package contact

import (
	"iter"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/internal/ascii"
	"recursiveai.org/go/onemail/internal/memo"
)

// Version is a vCard version.
type Version string

// The versions.
const (
	Version21 Version = "2.1"
	Version30 Version = "3.0"
	Version40 Version = "4.0"
)

// Card is the typed view of one VCARD. The embedded contentline.Component
// gives its lines.
type Card struct {
	*cl.Component
	file *File
}

// Version returns the version when it is 2.1, 3.0 or 4.0, else "".
func (c *Card) Version() Version {
	switch v := Version(strings.TrimSpace(c.VersionText())); v {
	case Version21, Version30, Version40:
		return v
	}
	return ""
}

// VersionText returns VERSION as written.
func (c *Card) VersionText() string { return c.derived().version }

// derived is what is read from the whole card. Every value asks for the
// version and callers ask for every group in turn, so neither is searched for
// each time.
type derived struct {
	version string
	groups  map[string][]*cl.Property
}

func (c *Card) derived() *derived {
	slot := memo.Of(c.Component)
	if kept := slot.Load(); kept != nil {
		if d, ok := (*kept).(*derived); ok {
			return d
		}
	}
	d := &derived{}
	if p := c.Property("VERSION"); p != nil {
		d.version = p.Value()
	}
	for _, n := range c.Nodes() {
		if p, ok := n.(*cl.Property); ok && p.Kind() == cl.LineProperty && p.Group() != "" {
			if d.groups == nil {
				d.groups = map[string][]*cl.Property{}
			}
			g := ascii.UpperASCII(p.Group())
			d.groups[g] = append(d.groups[g], p)
		}
	}
	v := any(d)
	slot.Store(&v)
	return d
}

func (c *Card) unescape(s string) string {
	// Without a backslash there is nothing to resolve in any version.
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	if c.Version() == Version21 {
		return cl.UnescapeText21(s)
	}
	// A backslash before any other character is dropped, as most readers do.
	var b strings.Builder
	b.Grow(len(s))
	for {
		i := strings.IndexByte(s, '\\')
		if i < 0 || i+1 == len(s) {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		if s[i+1] == 'n' || s[i+1] == 'N' {
			b.WriteByte('\n')
		} else {
			b.WriteByte(s[i+1])
		}
		s = s[i+2:]
	}
}

// compound is the properties whose value is components divided by semicolons
// (RFC 6350 sections 6.2.2, 6.2.7, 6.3.1, 6.6.4 and 6.7.7).
var compound = []string{"N", "ADR", "ORG", "GENDER", "CLIENTPIDMAP"}

// SetText gives the first property of this name the text, escaped as the
// card's version requires, or adds one. It is for one text, such as FN, NOTE
// or TITLE: in a property of several components, such as N or ORG, it sets one
// component, and a list such as CATEGORIES gets one item. An existing property
// keeps its parameters, except that a charset or transfer encoding is replaced.
//
// A vCard 4.0 text keeps its semicolons as they are unless the property has
// components (RFC 6350 section 3.4); 3.0 and a card of no known version escape
// them. A 2.1 text that has a line break or is not ASCII is written as UTF-8 in
// quoted-printable, its line breaks as CRLF, which is how they read back.
// The error is contentline.ErrInvalid for a name that cannot be written or a
// text holding NUL.
func (c *Card) SetText(name, value string) error {
	if strings.IndexByte(value, 0) >= 0 {
		return cl.ErrInvalid
	}
	raw, quoted := "", false
	// Read from the line: what Version keeps is dropped by every change.
	version := Version("")
	if p := c.Property("VERSION"); p != nil {
		version = Version(strings.TrimSpace(p.Value()))
	}
	switch version {
	case Version21:
		raw = cl.EscapeText21(value)
		if strings.ContainsFunc(value, func(r rune) bool { return r == '\r' || r == '\n' || r >= utf8.RuneSelf }) {
			raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
			raw = cl.EncodeQuotedPrintable([]byte(strings.ReplaceAll(raw, "\n", "\r\n")))
			quoted = true
		}
	case Version40:
		raw = cl.EscapeText(value)
		if !slices.ContainsFunc(compound, func(n string) bool { return strings.EqualFold(n, name) }) && strings.IndexByte(value, ';') >= 0 {
			// Every semicolon there is escaped, and a backslash of the text is
			// doubled, so this finds those escapes and nothing else.
			raw = strings.ReplaceAll(raw, `\;`, ";")
		}
	default:
		raw = cl.EscapeText(value)
	}
	p, err := c.Set(name, raw)
	if err != nil {
		return err
	}
	for _, n := range [...]string{"CHARSET", "ENCODING", "QUOTED-PRINTABLE", "BASE64"} {
		p.RemoveParam(n)
	}
	if quoted {
		if err := p.SetParam("CHARSET", "UTF-8"); err != nil {
			return err
		}
		return p.SetParam("ENCODING", "QUOTED-PRINTABLE")
	}
	return nil
}

// Text returns a property of this card as text: transfer encoding, charset
// and the escapes of the card's version removed.
func (c *Card) Text(p *cl.Property) string { return c.unescape(p.Decoded()) }

// each is the properties of this name in order, without a slice to hold them.
func (c *Card) each(name string) iter.Seq[*cl.Property] {
	return func(yield func(*cl.Property) bool) {
		for _, n := range c.Nodes() {
			if p, ok := n.(*cl.Property); ok && p.Is(name) && !yield(p) {
				return
			}
		}
	}
}

func (c *Card) texts(name string) []string {
	var out []string
	for p := range c.each(name) {
		out = append(out, c.Text(p))
	}
	return out
}

func (c *Card) first(name string) string {
	if p := c.Property(name); p != nil {
		return c.Text(p)
	}
	return ""
}

// split returns the unescaped, non-empty items of a list.
func (c *Card) split(s string, sep byte) []string {
	// An empty part, or a list of one, is the usual case.
	switch {
	case s == "":
		return nil
	case strings.IndexByte(s, sep) < 0:
		return []string{c.unescape(s)}
	}
	var out []string
	for _, v := range cl.SplitEscaped(s, sep) {
		if v != "" {
			out = append(out, c.unescape(v))
		}
	}
	return out
}

// fields splits a structured value into its components.
func fields(p *cl.Property) []string { return cl.SplitEscaped(p.Decoded(), ';') }

// FormattedName returns the first FN.
func (c *Card) FormattedName() string { return c.first("FN") }

// FormattedNames returns every FN.
func (c *Card) FormattedNames() []string { return c.texts("FN") }

// Name is a structured name, N.
type Name struct {
	Family, Given, Additional, Prefixes, Suffixes []string
}

// Names returns every N.
func (c *Card) Names() []Name {
	var out []Name
	for p := range c.each("N") {
		var n Name
		dst := []*[]string{&n.Family, &n.Given, &n.Additional, &n.Prefixes, &n.Suffixes}
		for i, f := range fields(p) {
			if i < len(dst) {
				*dst[i] = c.split(f, ',')
			}
		}
		out = append(out, n)
	}
	return out
}

// Value is a property that may repeat, with the parameters that qualify it.
type Value struct {
	Value string
	// Types are the TYPE values and bare vCard 2.1 parameters, in lower case.
	Types []string
	// Pref is the preference from 1, the most preferred, to 100; 0 when none
	// is stated.
	Pref                       int
	AltID                      string
	PID                        []string
	Language, ValueType, Label string
	// Property is the line, for other parameters.
	Property *cl.Property
}

// HasType reports whether the value has the type, in any letter case.
func (v Value) HasType(t string) bool {
	return slices.ContainsFunc(v.Types, func(x string) bool { return strings.EqualFold(x, t) })
}

func types(p *cl.Property) []string {
	var out []string
	for _, q := range p.Params() {
		switch {
		case q.Values == nil:
			switch ascii.UpperASCII(q.Name) {
			case "BASE64", "QUOTED-PRINTABLE", "8BIT", "7BIT":
			default:
				out = append(out, strings.ToLower(q.Name))
			}
		case strings.EqualFold(q.Name, "TYPE"):
			for _, v := range q.Values {
				for t := range strings.SplitSeq(v, ",") {
					if t != "" {
						out = append(out, strings.ToLower(t))
					}
				}
			}
		}
	}
	return out
}

var labelBreaks = strings.NewReplacer(`\n`, "\n", `\N`, "\n")

func (c *Card) value(p *cl.Property) Value {
	param := func(n string) string {
		s, _ := p.Param(n)
		return s
	}
	v := Value{
		Value: c.Text(p), Types: types(p), AltID: param("ALTID"), Language: param("LANGUAGE"),
		ValueType: param("VALUE"), Label: param("LABEL"), Property: p,
	}
	if strings.IndexByte(v.Label, '\\') >= 0 {
		v.Label = labelBreaks.Replace(v.Label)
	}
	for _, s := range p.ParamValues("PID") {
		v.PID = append(v.PID, strings.Split(s, ",")...)
	}
	// Most values state no preference, and Atoi would allocate to say so.
	pref := 0
	if s := param("PREF"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= 100 {
			pref = n
		}
	}
	if pref != 0 {
		v.Pref = pref
	} else if v.HasType("pref") {
		v.Pref = 1
	}
	return v
}

func (c *Card) values(name string) []Value {
	var out []Value
	for p := range c.each(name) {
		out = append(out, c.value(p))
	}
	return out
}

// Emails returns the EMAIL values.
func (c *Card) Emails() []Value { return c.values("EMAIL") }

// Phones returns the TEL values.
func (c *Card) Phones() []Value { return c.values("TEL") }

// URLs returns the URL values.
func (c *Card) URLs() []Value { return c.values("URL") }

// IMPPs returns the IMPP values.
func (c *Card) IMPPs() []Value { return c.values("IMPP") }

// Related returns the RELATED values.
func (c *Card) Related() []Value { return c.values("RELATED") }

// Languages returns the LANG values.
func (c *Card) Languages() []Value { return c.values("LANG") }

// TimeZones returns the TZ values.
func (c *Card) TimeZones() []Value { return c.values("TZ") }

// Address is a postal address, ADR.
type Address struct {
	POBox, Extended, Street, Locality, Region, PostalCode, Country []string
	// Types are as in [Value].
	Types []string
	// Property is the line, for its other parameters, LABEL among them.
	Property *cl.Property
}

// Addresses returns the ADR values.
func (c *Card) Addresses() []Address {
	var out []Address
	for p := range c.each("ADR") {
		a := Address{Types: types(p), Property: p}
		dst := []*[]string{&a.POBox, &a.Extended, &a.Street, &a.Locality, &a.Region, &a.PostalCode, &a.Country}
		for i, f := range fields(p) {
			if i < len(dst) {
				*dst[i] = c.split(f, ',')
			}
		}
		out = append(out, a)
	}
	return out
}

// Organizations returns every ORG as its name followed by its units.
func (c *Card) Organizations() [][]string {
	var out [][]string
	for p := range c.each("ORG") {
		parts := fields(p)
		org := make([]string, 0, len(parts))
		for _, f := range parts {
			org = append(org, c.unescape(f))
		}
		for len(org) > 0 && org[len(org)-1] == "" {
			org = org[:len(org)-1]
		}
		out = append(out, org)
	}
	return out
}

// Titles returns the TITLE values.
func (c *Card) Titles() []string { return c.texts("TITLE") }

// Roles returns the ROLE values.
func (c *Card) Roles() []string { return c.texts("ROLE") }

// Notes returns the NOTE values.
func (c *Card) Notes() []string { return c.texts("NOTE") }

func (c *Card) lists(name string) []string {
	var out []string
	for p := range c.each(name) {
		out = append(out, c.split(p.Decoded(), ',')...)
	}
	return out
}

// Nicknames returns the NICKNAME items.
func (c *Card) Nicknames() []string { return c.lists("NICKNAME") }

// Categories returns the CATEGORIES items.
func (c *Card) Categories() []string { return c.lists("CATEGORIES") }

// UID returns the UID.
func (c *Card) UID() string { return c.first("UID") }

// CardKind returns KIND, such as "individual" or "group", as written.
func (c *Card) CardKind() string { return c.first("KIND") }

// Members returns the MEMBER URIs of a group card.
func (c *Card) Members() []string { return c.texts("MEMBER") }

// Revision returns REV as written.
func (c *Card) Revision() string { return c.first("REV") }

// RevisionTime returns the instant of REV. A date alone is midnight, and a
// time without a zone is read as UTC.
func (c *Card) RevisionTime() (time.Time, bool) {
	d, ok := cl.ParsePartialDate(c.Revision())
	if !ok || d.Year == 0 || d.Month == 0 || d.Day == 0 {
		return time.Time{}, false
	}
	t := time.Date(d.Year, time.Month(d.Month), d.Day, max(d.Hour, 0), max(d.Minute, 0), max(d.Second, 0), 0, time.UTC)
	if z := strings.ReplaceAll(d.Offset, ":", ""); len(z) == 3 || len(z) == 5 {
		if len(z) == 3 {
			z += "00"
		}
		if o, ok := cl.ParseUTCOffset(z); ok {
			t = t.Add(-time.Duration(o.Total()) * time.Second)
		}
	}
	return t, true
}

func (c *Card) dates(name string) (dates []cl.PartialDate, text string) {
	for p := range c.each(name) {
		if kind, _ := p.Param("VALUE"); !strings.EqualFold(kind, "text") {
			if d, ok := cl.ParsePartialDate(p.Value()); ok {
				dates = append(dates, d)
				continue
			}
		}
		if text == "" {
			text = c.Text(p)
		}
	}
	return dates, text
}

// Birthdays returns the BDAY values that are dates.
func (c *Card) Birthdays() []cl.PartialDate {
	d, _ := c.dates("BDAY")
	return d
}

// BirthdayText returns the first BDAY given as text, or "".
func (c *Card) BirthdayText() string {
	_, s := c.dates("BDAY")
	return s
}

// Anniversaries returns the ANNIVERSARY values that are dates.
func (c *Card) Anniversaries() []cl.PartialDate {
	d, _ := c.dates("ANNIVERSARY")
	return d
}

// AnniversaryText returns the first ANNIVERSARY given as text, or "".
func (c *Card) AnniversaryText() string {
	_, s := c.dates("ANNIVERSARY")
	return s
}

// Gender is the GENDER property (RFC 6350 section 6.2.7).
type Gender struct{ Sex, Identity string }

// Gender returns GENDER.
func (c *Card) Gender() (Gender, bool) {
	p := c.Property("GENDER")
	if p == nil {
		return Gender{}, false
	}
	f := fields(p)
	g := Gender{Sex: c.unescape(f[0])}
	if len(f) > 1 {
		g.Identity = c.unescape(strings.Join(f[1:], ";"))
	}
	return g, true
}

// Geo is a position.
type Geo struct{ Latitude, Longitude float64 }

// Geos returns the GEO positions, from "lat;lon" or a geo URI.
func (c *Card) Geos() []Geo {
	var out []Geo
	for _, p := range c.Properties("GEO") {
		s := c.Text(p)
		var a, b string
		var ok bool
		if len(s) >= 4 && strings.EqualFold(s[:4], "geo:") {
			s, _, _ = strings.Cut(s[4:], ";")
			var rest string
			a, rest, ok = strings.Cut(s, ",")
			b, _, _ = strings.Cut(rest, ",")
		} else {
			a, b, ok = strings.Cut(p.Decoded(), ";")
		}
		lat, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
		lon, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
		if ok && err1 == nil && err2 == nil && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			out = append(out, Geo{lat, lon})
		}
	}
	return out
}

// Extensions returns the X- properties.
func (c *Card) Extensions() []*cl.Property {
	var out []*cl.Property
	for _, p := range c.Properties("") {
		if n := p.Name(); len(n) > 2 && strings.EqualFold(n[:2], "X-") {
			out = append(out, p)
		}
	}
	return out
}

// Groups returns the property groups in order of first use, compared without
// letter case and returned as first written.
func (c *Card) Groups() []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range c.Properties("") {
		if g := p.Group(); g != "" && !seen[ascii.UpperASCII(g)] {
			seen[ascii.UpperASCII(g)] = true
			out = append(out, g)
		}
	}
	return out
}

// Group returns the properties of a group, compared without letter case.
func (c *Card) Group(name string) []*cl.Property {
	return slices.Clone(c.derived().groups[ascii.UpperASCII(name)])
}
