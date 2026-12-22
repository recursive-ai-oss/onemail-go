package contentline

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// The JSON and XML forms share one model: components holding typed
// properties. This file maps it to and from content lines.

// ErrFormat is returned when input is not the form asked for at all.
var ErrFormat = errors.New("contentline: not a recognised form")

// Loss is something a JSON or XML form could not carry as it was.
type Loss struct {
	Code item.Code
	// Property is the path of the first property or component it happened to,
	// such as "vcalendar/vevent/summary", or "".
	Property string
	// Count is how often it happened.
	Count int
}

// The losses.
const (
	LossFolding                  item.Code = "folding"
	LossNameCase                 item.Code = "name-case"
	LossItemOrder                item.Code = "item-order"
	LossLineNotCarried           item.Code = "line-not-carried"
	LossRedundantValueParameter  item.Code = "redundant-value-parameter"
	LossDuplicateParameterMerged item.Code = "duplicate-parameter-merged"
	LossCharsetRemoved           item.Code = "charset-removed"
	LossTransferEncodingRemoved  item.Code = "transfer-encoding-removed"
	LossBareParameterAsType      item.Code = "bare-parameter-as-type"
	LossInlineBinaryAsDataURI    item.Code = "inline-binary-as-data-uri"
	LossValueNotRepresentable    item.Code = "value-not-representable"
	LossStructuredPadded         item.Code = "structured-padded"
	LossExtraComponentsDropped   item.Code = "extra-components-dropped"
	LossVersionNotCarried        item.Code = "version-not-carried"
	LossGroupNotCarried          item.Code = "group-not-carried"
	LossComponentNotCarried      item.Code = "component-not-carried"
	LossPropertyNotCarried       item.Code = "property-not-carried"
	LossParameterNotCarried      item.Code = "parameter-not-carried"
	LossTypeNameNotCarried       item.Code = "type-name-not-carried"
	LossInvalidXMLCharacter      item.Code = "invalid-xml-character"
	LossVersionSpecificForm      item.Code = "version-specific-form"
	LossAmbiguousValueType       item.Code = "ambiguous-value-type"
)

// Defects of reading a JSON or XML form. Offsets are byte positions in the
// form, or -1.
const (
	DefectInputTooLarge           item.Code = "input-too-large"
	DefectNodeLimitExceeded       item.Code = "node-limit-exceeded"
	DefectStringTooLong           item.Code = "string-too-long"
	DefectNotWellFormed           item.Code = "not-well-formed"
	DefectUnrecognizedRoot        item.Code = "unrecognized-root"
	DefectMalformedStructure      item.Code = "malformed-structure"
	DefectParameterValueNotString item.Code = "parameter-value-not-string"
	DefectMissingValueElement     item.Code = "missing-value-element"
	DefectDTDProhibited           item.Code = "dtd-prohibited"
	DefectDuplicateKey            item.Code = "duplicate-key"
	// Content of another namespace inside a property, which is dropped.
	DefectForeignContent item.Code = "foreign-content"
	// A JSON value of the wrong kind for its type, which is taken as text.
	DefectValueShape item.Code = "value-shape"
	// Value elements of different types in one property; all are read as
	// the first.
	DefectMixedValueTypes item.Code = "mixed-value-types"
	// A line break in a value whose type has no escape for one.
	DefectLineBreakEscaped item.Code = "line-break-escaped"
)

// FormLimits bound reading a JSON or XML form. A zero field keeps the
// default; a negative one removes the limit.
type FormLimits struct {
	MaxInputBytes  int // default 256 MiB
	MaxDepth       int // nesting of arrays or elements; default 128
	MaxNodes       int // default 4,000,000
	MaxStringBytes int // one string; default 16 MiB
}

// DefaultFormLimits returns the limits used when none are given.
func DefaultFormLimits() FormLimits { return FormLimits{256 << 20, 128, 4_000_000, 16 << 20} }

type formConfig struct {
	indent, array bool
	limits        FormLimits
}

// FormOption changes how a form is written or read.
type FormOption func(*formConfig)

// Indented writes the form over several lines.
func Indented() FormOption { return func(c *formConfig) { c.indent = true } }

// AlwaysArray writes JSON as an array of components even when there is one.
func AlwaysArray() FormOption { return func(c *formConfig) { c.array = true } }

// WithFormLimits sets the limits of reading a form.
func WithFormLimits(l FormLimits) FormOption { return func(c *formConfig) { c.limits = l } }

func newFormConfig(opts []FormOption) formConfig {
	var c formConfig
	for _, o := range opts {
		o(&c)
	}
	d, l := DefaultFormLimits(), &c.limits
	l.MaxInputBytes = resolveLimit(l.MaxInputBytes, d.MaxInputBytes)
	l.MaxDepth = resolveLimit(l.MaxDepth, d.MaxDepth)
	l.MaxNodes = resolveLimit(l.MaxNodes, d.MaxNodes)
	l.MaxStringBytes = resolveLimit(l.MaxStringBytes, d.MaxStringBytes)
	return c
}

type fcomp struct {
	name  string // lower case
	props []*fprop
	comps []*fcomp
}

type fparam struct {
	name   string // lower case
	values []string
}

type valueKind uint8

const (
	vString valueKind = iota // s
	vStruct                  // fields, each with its items
	vRecur                   // parts
	vPeriod                  // s is the start, s2 the end or duration
	vXML                     // s is an element from another namespace
)

type fvalue struct {
	kind   valueKind
	s, s2  string
	fields [][]string
	parts  []fparam
}

type fprop struct {
	name   string // lower case
	group  string
	params []fparam
	typ    string
	values []fvalue
}

func (p *fprop) param(name string) *fparam {
	for i := range p.params {
		if p.params[i].name == name {
			return &p.params[i]
		}
	}
	return nil
}

func (p *fprop) removeParam(name string) {
	p.params = slices.DeleteFunc(p.params, func(q fparam) bool { return q.name == name })
}

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	icalText     = words("calscale method prodid version categories class comment description location resources status summary transp tzid tzname contact related-to uid action request-status name color")
	icalMulti    = words("categories resources exdate rdate freebusy")
	icalDateTime = words("completed dtend due dtstart exdate recurrence-id rdate created dtstamp last-modified")
	icalTypes    = map[string]string{
		"attach": "uri", "tzurl": "uri", "url": "uri", "source": "uri", "image": "uri", "conference": "uri",
		"attendee": "cal-address", "organizer": "cal-address",
		"percent-complete": "integer", "priority": "integer", "repeat": "integer", "sequence": "integer", "geo": "float",
		"duration": "duration", "trigger": "duration", "refresh-interval": "duration", "freebusy": "period",
		"tzoffsetfrom": "utc-offset", "tzoffsetto": "utc-offset", "rrule": "recur", "exrule": "recur",
	}

	cardText  = words("version fn n kind gender adr org title role note nickname categories tel email label mailer prodid class name profile clientpidmap tz xml sort-string agent")
	cardURI   = words("photo logo sound url source impp related member uid key geo fburl caladruri caluri")
	cardMulti = words("nickname categories")
	// structured names the properties split at semicolons, with their number
	// of fields.
	cardStructured = map[string]int{"n": 5, "adr": 7, "org": 0, "gender": 0, "clientpidmap": 0}
	// splitParams hold lists even when quoted.
	splitParams = words("type pid sort-as")
)

func defaultType(card bool, name, version string) string {
	if card {
		switch {
		case cardText[name]:
			return "text"
		case name == "uid" && version != "4.0":
			return "text"
		case name == "geo" && version != "4.0":
			return "float"
		case cardURI[name]:
			return "uri"
		case name == "bday" || name == "anniversary":
			return "date-and-or-time"
		case name == "rev":
			return "timestamp"
		case name == "lang":
			return "language-tag"
		}
		return "unknown"
	}
	switch {
	case icalText[name]:
		return "text"
	case icalDateTime[name]:
		return "date-time"
	}
	if t := icalTypes[name]; t != "" {
		return t
	}
	return "unknown"
}

// extended rewrites a basic date, time, date-time or offset with its
// separators, and basic removes them.
func extendedDate(s string) string {
	switch {
	case len(s) == 8 && number(s) >= 0:
		return s[:4] + "-" + s[4:6] + "-" + s[6:]
	case len(s) == 6 && strings.HasPrefix(s, "--") && number(s[2:]) >= 0:
		return s[:4] + "-" + s[4:]
	}
	return s
}

func extendedClock(s string) string {
	zone := ""
	if i := strings.IndexAny(s, "Zz+"); i >= 0 {
		s, zone = s[:i], s[i:]
	} else if i := strings.LastIndexByte(s, '-'); i > 0 && s[i-1] != '-' {
		s, zone = s[:i], s[i:]
	}
	if !strings.Contains(s, ":") {
		lead := 0
		for lead < len(s) && s[lead] == '-' {
			lead++
		}
		rest := s[lead:]
		var parts []string
		for len(rest) > 2 {
			parts, rest = append(parts, rest[:2]), rest[2:]
		}
		s = s[:lead] + strings.Join(append(parts, rest), ":")
	}
	return s + extendedOffset(zone)
}

func extendedOffset(s string) string {
	if len(s) >= 5 && (s[0] == '+' || s[0] == '-') && !strings.Contains(s, ":") {
		out := s[:3] + ":" + s[3:5]
		if len(s) == 7 {
			out += ":" + s[5:]
		}
		return out
	}
	return s
}

func extendedDateTime(s string) string {
	d, c, ok := strings.Cut(s, "T")
	if !ok {
		return extendedDate(s)
	}
	return extendedDate(d) + "T" + extendedClock(c)
}

func basicDateTime(s string) string {
	d, c, hasTime := strings.Cut(s, "T")
	switch {
	case strings.HasPrefix(d, "---"):
	case strings.HasPrefix(d, "--"):
		d = "--" + strings.ReplaceAll(d[2:], "-", "")
	case len(d) == 10:
		d = strings.ReplaceAll(d, "-", "")
	}
	if !hasTime {
		return d
	}
	return d + "T" + strings.ReplaceAll(c, ":", "")
}

func canonicalNumber(s string, float bool) (string, bool) {
	if !float {
		n, err := strconv.ParseInt(s, 10, 64)
		return strconv.FormatInt(n, 10), err == nil
	}
	neg := strings.HasPrefix(s, "-")
	t := strings.TrimLeft(s, "+-")
	a, b, dot := strings.Cut(t, ".")
	if len(s)-len(t) > 1 || number0(a) || dot && number0(b) {
		return "", false
	}
	a = strings.TrimLeft(a, "0")
	if a == "" {
		a = "0"
	}
	if dot {
		a += "." + b
	}
	if neg {
		a = "-" + a
	}
	return a, true
}

// number0 reports that s is not a run of digits.
func number0(s string) bool {
	return s == "" || strings.Trim(s, "0123456789") != ""
}

// recurParts turns a rule into its parts, or reports that it is not one.
func recurParts(s string) ([]fparam, bool) {
	if _, ok := ParseRule(s, ""); !ok {
		return nil, false
	}
	var out []fparam
	for _, part := range strings.Split(s, ";") {
		if part == "" {
			continue
		}
		n, v, _ := strings.Cut(part, "=")
		q := fparam{name: strings.ToLower(n), values: strings.Split(v, ",")}
		switch q.name {
		case "freq", "wkst", "byday", "skip", "rscale":
			for i := range q.values {
				q.values[i] = UpperASCII(q.values[i])
			}
		case "until":
			q.values = []string{extendedDateTime(v)}
		case "count", "interval", "bysecond", "byminute", "byhour", "bymonthday", "byyearday", "byweekno", "bymonth", "bysetpos":
			for i := range q.values {
				if n, ok := canonicalNumber(q.values[i], false); ok {
					q.values[i] = n
				}
			}
		default:
			q.values = []string{v}
		}
		out = append(out, q)
	}
	return out, true
}

// typedValue converts one value of a type, and false when it is not of it.
func typedValue(s, typ string, card bool) (fvalue, bool) {
	v := fvalue{s: s}
	switch typ {
	case "date", "date-time":
		t, ok := ParseTime(s, "")
		if !ok || (t.Kind == TimeDate) != (typ == "date") {
			return v, false
		}
		v.s = extendedDateTime(strings.ToUpper(s))
	case "time":
		if _, ok := ParsePartialDate("T" + s); !ok {
			return v, false
		}
		v.s = extendedClock(s)
	case "date-and-or-time", "timestamp":
		if _, ok := ParsePartialDate(s); !ok {
			return v, false
		}
		if strings.HasPrefix(s, "T") {
			v.s = "T" + extendedClock(s[1:])
		} else {
			v.s = extendedDateTime(s)
		}
	case "utc-offset":
		plain := strings.ReplaceAll(s, ":", "")
		if _, ok := ParseUTCOffset(plain); !ok {
			return v, false
		}
		v.s = extendedOffset(plain)
	case "duration":
		if _, ok := ParseDuration(s); !ok {
			return v, false
		}
	case "period":
		a, b, _ := strings.Cut(s, "/")
		if _, ok := ParsePeriod(s, ""); !ok {
			return v, false
		}
		if _, ok := ParseTime(b, ""); ok {
			b = extendedDateTime(b)
		}
		return fvalue{kind: vPeriod, s: extendedDateTime(a), s2: b}, true
	case "integer", "float":
		n, ok := canonicalNumber(s, typ == "float")
		if !ok {
			return v, false
		}
		v.s = n
	case "boolean":
		if !equalFold(s, "true") && !equalFold(s, "false") {
			return v, false
		}
		v.s = strings.ToLower(s)
	case "recur":
		parts, ok := recurParts(s)
		return fvalue{kind: vRecur, parts: parts}, ok
	case "text":
		v.s = UnescapeText(s)
	case "uri", "cal-address":
		if card {
			v.s = unescape(s, `\;,:`, false)
		}
	}
	return v, true
}
