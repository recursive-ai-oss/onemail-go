package convert

import (
	"fmt"
	"slices"
	"strings"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

const (
	icalDate  = "20060102"
	icalLocal = "20060102T150405"
	icalUTC   = "20060102T150405Z"
)

// cleanText makes text safe for a content line: line ends become LF and other
// control characters, which RFC 5545 section 3.1 does not allow, are removed.
func cleanText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\r\n", "\n"), "\r", "\n")
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7F {
			return -1
		}
		return r
	}, s)
}

// cleanLine is cleanText for a value that has no line breaks.
func cleanLine(s string) string { return strings.ReplaceAll(cleanText(s), "\n", " ") }

// line appends a property whose value is already in content line form. params
// are name and value pairs.
func line(c *cl.Component, name, value string, params ...string) {
	// NewProperty refuses only a bad name, a line break or NUL, none of which
	// reach it: names are constants and values are cleaned.
	p, err := cl.NewProperty(name, value)
	if err != nil {
		return
	}
	for i := 0; i+1 < len(params); i += 2 {
		if params[i+1] != "" {
			_ = p.AddParam(cl.Param{Name: params[i], Values: []string{params[i+1]}})
		}
	}
	_ = c.AddProperty(p)
}

// text appends a TEXT property, unless the text is empty.
func text(c *cl.Component, name, value string) {
	if value = cleanText(value); value != "" {
		line(c, name, cl.EscapeText(value))
	}
}

// child appends a new component.
func child(c *cl.Component, name string) *cl.Component {
	n, _ := cl.NewComponent(name)
	_ = c.Add(n)
	return n
}

// when is a time as iCalendar states it: a day, a wall clock time in a zone, or
// an instant in UTC. A zero value means no time.
type when struct {
	t    time.Time // wall clock time when date is set or zone is not nil
	date bool
	zone *zone
}

func (w when) value() (value, tzid, kind string) {
	switch {
	case w.date:
		return w.t.Format(icalDate), "", "DATE"
	case w.zone != nil:
		return w.t.Format(icalLocal), w.zone.id, ""
	}
	return w.t.UTC().Format(icalUTC), "", ""
}

func timeLine(c *cl.Component, name string, w when) {
	if w.t.IsZero() || w.t.Year() < 1 || w.t.Year() > 9999 {
		return
	}
	v, tzid, kind := w.value()
	line(c, name, v, "VALUE", kind, "TZID", tzid)
}

func utcLine(c *cl.Component, name string, t time.Time) { timeLine(c, name, when{t: t}) }

// minutesDuration writes a DURATION of whole minutes.
func minutesDuration(minutes int64) string {
	sign := ""
	if minutes < 0 {
		sign, minutes = "-", -minutes
	}
	switch {
	case minutes == 0:
		return "PT0M"
	case minutes%(24*60) == 0:
		return fmt.Sprintf("%sP%dD", sign, minutes/(24*60))
	case minutes%60 == 0:
		return fmt.Sprintf("%sPT%dH", sign, minutes/60)
	}
	return fmt.Sprintf("%sPT%dM", sign, minutes)
}

// mailto returns the calendar user address of an SMTP address, and false when
// the address is not one.
func mailto(a item.Address) (string, bool) {
	addr := cleanLine(a.Addr)
	if !strings.Contains(addr, "@") || strings.ContainsAny(addr, " \t\"<>") && !strings.HasPrefix(addr, `"`) {
		return "", false
	}
	return "mailto:" + addr, true
}

// globalUID returns the UID a global object ID stands for (MS-OXCICAL section
// 2.1.3.1.1.20.26), and false for an ID too short to be one.
func globalUID(id []byte) (string, bool) {
	// Class ID (16), instance date (4), creation time (8), reserved (8),
	// size (4), then data.
	if len(id) < 40 {
		return "", false
	}
	data := id[40:]
	if n := uint64(id[36]) | uint64(id[37])<<8 | uint64(id[38])<<16 | uint64(id[39])<<24; n < uint64(len(data)) {
		data = data[:n]
	}
	if rest, ok := strings.CutPrefix(string(data), "vCal-Uid\x01\x00\x00\x00"); ok {
		rest, _, _ = strings.Cut(rest, "\x00")
		if rest = cleanLine(rest); rest != "" {
			return rest, true
		}
	}
	// The instance date is zeroed so that every instance of a series has the
	// UID of the series.
	clean := slices.Clone(id)
	clear(clean[16:20])
	return fmt.Sprintf("%X", clean), true
}

// limited returns at most max elements, reporting a cut.
func limited[T any](r *reporter, list []T, max int, name, path string) []T {
	if len(list) <= max {
		return list
	}
	r.Add(item.Loss{Family: item.FamilyMAPI, Name: name, Kind: item.LossDropped, Code: CodeLimitExceeded, Reason: "over the limit of the conversion", Path: path})
	return list[:max]
}

// blobDefects reports a binary structure that could only partly be read.
func (r *reporter) blobDefects(k mapi.Key, path string, defects []item.Defect) {
	for _, d := range defects {
		switch d.Code {
		case mapi.DefectCountOutOfRange:
			r.property(k, path, item.LossApproximated, CodeLimitExceeded, "more entries than the limit allows")
		case mapi.DefectTruncated, mapi.DefectValueOutOfRange, mapi.DefectUnexpectedVersion:
			r.property(k, path, item.LossApproximated, CodeDamagedStructure, "the structure is damaged")
		}
	}
}
