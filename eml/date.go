package eml

import (
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/item"
)

var months = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}

var weekdays = map[string]time.Weekday{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}

// zoneNames are the obsolete named zones of RFC 5322 section 4.3, in hours.
var zoneNames = map[string]int{"ut": 0, "utc": 0, "gmt": 0, "est": -5, "edt": -4, "cst": -6, "cdt": -5,
	"mst": -7, "mdt": -6, "pst": -8, "pdt": -7}

func digits(s string) (int, bool) {
	if len(s) == 0 || len(s) > 9 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, _ := strconv.Atoi(s)
	return n, true
}

// ParseDate reads a date in the form of RFC 5322 section 3.3, the obsolete
// forms of section 4.3 and common damage. When nothing usable is there the Date
// is zero (d.Time.IsZero) and the defects say why.
func ParseDate(b []byte) (d item.Date, defects []item.Defect) {
	var f found
	var lentTokens [24]token
	var lentWords [8]string
	words := lentWords[:0]
	// The words are cut from one copy of the field.
	b = b[:min(len(b), 1024)]
	field := string(b)
	for _, t := range tokenize(lentTokens[:0], b, &f) {
		if t.kind == tokComment {
			continue
		}
		text := field[t.start:t.end]
		// The obsolete syntax allows white space around the colons of a time.
		if n := len(words); n > 0 && (t.kind == ':' || strings.HasSuffix(words[n-1], ":")) {
			words[n-1] += text
			continue
		}
		if t.kind != ',' {
			words = append(words, text)
		}
	}
	f = nil
	invalid := func() (item.Date, []item.Defect) {
		f.add(DefectInvalidDate, 0)
		return item.Date{}, f
	}
	weekday, hasWeekday := time.Weekday(0), false
	if len(words) > 0 && len(words[0]) >= 3 {
		if w, ok := weekdays[strings.ToLower(words[0][:3])]; ok {
			weekday, hasWeekday, words = w, true, words[1:]
		}
	}
	if len(words) < 4 {
		return invalid()
	}
	day, ok := digits(words[0])
	month := months[strings.ToLower(words[1][:min(3, len(words[1]))])]
	year, okYear := digits(words[2])
	if !ok || !okYear || month == 0 || len(words[2]) < 2 {
		return invalid()
	}
	// A four-digit year below 100 is a two-digit year some program padded.
	switch {
	case len(words[2]) == 2 || year < 100:
		f.add(DefectAmbiguousTwoDigitYear, 0)
		if year < 69 {
			year += 2000
		} else {
			year += 1900
		}
	case len(words[2]) == 3:
		f.add(DefectThreeDigitYear, 0)
		year += 1900
	}
	clock := strings.Split(words[3], ":")
	if len(clock) < 2 || len(clock) > 3 {
		return invalid()
	}
	if len(clock) == 3 {
		if whole, fraction, cut := strings.Cut(clock[2], "."); cut {
			if _, ok := digits(fraction); ok {
				f.add(DefectFractionalSeconds, 0)
				clock[2] = whole
			}
		}
	} else {
		clock = append(clock, "0")
	}
	hour, ok1 := digits(clock[0])
	minute, ok2 := digits(clock[1])
	second, ok3 := digits(clock[2])
	if !ok1 || !ok2 || !ok3 || hour > 23 || minute > 59 || second > 60 || year > 9999 ||
		day < 1 || time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Day() != day {
		return invalid()
	}
	if second == 60 {
		f.add(DefectLeapSecond, 0)
		second = 59
	}
	offset, known := 0, false
	if len(words) > 4 {
		zone := words[4]
		if hours, ok := zoneNames[strings.ToLower(zone)]; ok {
			offset, known = hours*3600, true
		} else if n, ok := digits(zone[1:]); ok && len(zone) == 5 && (zone[0] == '+' || zone[0] == '-') {
			switch {
			case n/100 > 23 || n%100 > 59:
				f.add(DefectInvalidTimeZone, 0)
			case zone != "-0000":
				offset, known = (n/100*60+n%100)*60, true
				if zone[0] == '-' {
					offset = -offset
				}
			}
		}
	}
	if !known && f.lacks(DefectInvalidTimeZone) {
		f.add(DefectUnknownTimeZone, 0)
	}
	zone := time.UTC
	if offset != 0 {
		zone = time.FixedZone("", offset)
	}
	t := time.Date(year, month, day, hour, minute, second, 0, zone)
	if hasWeekday && t.Weekday() != weekday {
		f.add(DefectWeekdayMismatch, 0)
	}
	return item.Date{Time: t, ZoneKnown: known}, f
}

func (f found) lacks(code item.Code) bool {
	for _, d := range f {
		if d.Code == code {
			return false
		}
	}
	return true
}

// FormatDate writes t as an RFC 5322 date with its numeric zone offset, such as
// "Mon, 14 May 2001 16:39:00 -0700".
func FormatDate(t time.Time) string { return t.Format("Mon, 2 Jan 2006 15:04:05 -0700") }

// ParseMessageIDs reads the identifiers in a Message-ID, In-Reply-To,
// References or Content-ID value, without their angle brackets. A value with
// no angle brackets gives its words that hold an "@", reported as invalid.
func ParseMessageIDs(b []byte) ([]string, []item.Defect) {
	var f found
	var ids []string
	var loose []string
	angled := false
	for _, t := range tokenize(nil, b, &f) {
		switch {
		case t.kind == '<':
			angled = true
			ids = append(ids, "")
		case t.kind == '>':
			if angled && ids[len(ids)-1] == "" {
				ids = ids[:len(ids)-1]
				f.add(DefectInvalidMessageID, t.start)
			}
			angled = false
		case t.kind == tokComment:
		case angled:
			// Appending token by token drops white space within the brackets.
			// The length bound keeps a hostile value linear.
			if last := len(ids) - 1; len(ids[last]) < 4096 {
				ids[last] += eightBit(b[t.start:t.end], t.start, &f)
			}
		default:
			if t.kind == '@' && t.start > 0 || t.kind != ',' {
				loose = append(loose, string(b[t.start:t.end]))
			}
		}
	}
	if angled {
		f.add(DefectInvalidMessageID, len(b))
	}
	if len(ids) == 0 && len(loose) > 0 {
		f.add(DefectInvalidMessageID, 0)
		for _, w := range strings.Fields(string(b)) {
			if strings.Contains(w, "@") {
				ids = append(ids, w)
			}
		}
	}
	return ids, f
}
