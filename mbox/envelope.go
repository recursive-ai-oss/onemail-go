package mbox

import (
	"bytes"
	"strings"
	"time"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Envelope is what an envelope line says.
type Envelope struct {
	// Sender is the word after "From ".
	Sender string
	// DateText is the rest of the line.
	DateText string
	// Date is DateText read as an asctime date, with an optional numeric zone
	// before the year, or as an RFC 5322 date. It is zero when it is neither.
	// Without a zone it is in UTC and ZoneKnown is false.
	Date item.Date
}

// ParseEnvelope reads an envelope line, with or without its line ending. ok is
// false when the line does not start "From ".
func ParseEnvelope(line []byte) (e Envelope, ok bool) {
	rest, ok := bytes.CutPrefix(trimEOL(line), from)
	if !ok {
		return Envelope{}, false
	}
	rest = bytes.TrimLeft(rest, " \t")
	sender, date := rest, []byte(nil)
	if i := bytes.IndexAny(rest, " \t"); i >= 0 {
		sender, date = rest[:i], bytes.Trim(rest[i:], " \t")
	}
	e.Sender = charset.DecodeUnknown(sender)
	e.DateText = charset.DecodeUnknown(date)
	e.Date = envelopeDate(e.DateText)
	return e, true
}

func envelopeDate(s string) item.Date {
	if f := strings.Fields(s); len(f) >= 5 {
		t := strings.Join(f[:5], " ")
		if len(f) >= 6 && (f[4][0] == '+' || f[4][0] == '-') {
			if d, err := time.Parse("Mon Jan 2 15:04:05 -0700 2006", strings.Join(f[:6], " ")); err == nil {
				_, offset := d.Zone()
				return item.Date{Time: d.In(time.FixedZone("", offset)), ZoneKnown: true}
			}
		}
		for _, layout := range []string{"Mon Jan 2 15:04:05 2006", "Mon Jan 2 15:04 2006"} {
			if d, err := time.Parse(layout, t); err == nil {
				return item.Date{Time: d}
			}
		}
	}
	d, _ := eml.ParseDate([]byte(s))
	return d
}

const months = "janfebmaraprmayjunjulaugsepoctnovdec"

// isEnvelope reports whether a "From " line reads as an envelope line
// (RFC 4155): after the sender there is a month name next to a day of one or
// two digits, and later a time.
func isEnvelope(line []byte) bool {
	rest := bytes.TrimLeft(trimEOL(line)[len(from):], " \t")
	i := bytes.IndexAny(rest, " \t")
	if i < 0 {
		return false
	}
	rest = rest[i:]
	var prevMonth, prevDay, dated bool
	for len(rest) > 0 {
		rest = bytes.TrimLeft(rest, " \t")
		end := bytes.IndexAny(rest, " \t")
		if end < 0 {
			end = len(rest)
		}
		word := rest[:end]
		rest = rest[end:]
		if dated && bytes.IndexByte(word, ':') >= 0 {
			return true
		}
		month, day := isMonth(word), isDay(word)
		dated = dated || month && prevDay || day && prevMonth
		prevMonth, prevDay = month, day
	}
	return false
}

func isMonth(w []byte) bool {
	if len(w) != 3 {
		return false
	}
	i := strings.Index(months, strings.ToLower(string(w)))
	return i >= 0 && i%3 == 0
}

func isDay(w []byte) bool {
	w = bytes.TrimSuffix(w, []byte(","))
	if len(w) < 1 || len(w) > 2 {
		return false
	}
	for _, c := range w {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func trimEOL(line []byte) []byte {
	if n := len(line); n > 0 && line[n-1] == '\n' {
		line = line[:n-1]
		if n := len(line); n > 0 && line[n-1] == '\r' {
			line = line[:n-1]
		}
	}
	return line
}

func isEmptyLine(line []byte) bool {
	return string(line) == "\n" || string(line) == "\r\n"
}
