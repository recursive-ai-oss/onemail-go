package compose

import (
	"encoding/base64"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onemail/eml"
)

// What is taken from an original need not fit the form it is written in: a
// header line is at most 998 octets and breaks only before white space
// (RFC 5322 section 2.1.1). Any original must still be answerable, so such a
// value is written another way, or left out and reported.

const maxLine = 998

// foldable reports whether text written as it stands, raw UTF-8 included, can
// be folded into lines of the field name.
func foldable(name, text string) bool {
	room := maxLine - len(name) - 2
	start, inWord := 0, false
	for i := 0; i < len(text); i++ {
		if blank := text[i] == ' ' || text[i] == '\t'; blank && inWord {
			start, inWord = i, false
		} else if !blank {
			inWord = true
		}
		if i+1-start > room {
			return false
		}
	}
	return true
}

// encodedField writes text as encoded words only, spaces included, so that it
// folds whatever it holds and reads back the same (RFC 2047).
func encodedField(name, text string) (eml.Field, error) {
	// 39 bytes make a word of 64 characters, which fits a line beside the name.
	const most = 39
	line := []byte(name + ":")
	for len(text) > 0 {
		n := min(most, len(text))
		for n < len(text) && n > most-utf8.UTFMax && !utf8.RuneStart(text[n]) {
			n--
		}
		line = append(line, " =?utf-8?b?"...)
		line = base64.StdEncoding.AppendEncode(line, []byte(text[:n]))
		line = append(line, "?=\r\n"...)
		text = text[n:]
	}
	// A field that was read is kept as it is.
	m, err := eml.Parse(append(line, '\r', '\n'))
	if err != nil {
		return eml.Field{}, err
	}
	f, ok := m.Root.Header.Lookup(name)
	if !ok {
		return eml.Field{}, eml.ErrInvalidHeader
	}
	return f, nil
}

// writableAddress reports whether a can be written in an address field.
func (c *composer) writableAddress(a eml.Address) bool {
	// Only a very long name, or a quote in a domain literal, can stand in the
	// way, so most addresses need no trial.
	if len(a.Name) <= 400 && !strings.Contains(a.Addr, `"`) {
		return true
	}
	_, err := (&eml.Draft{From: []eml.Address{{Addr: "nobody@invalid"}}, To: []eml.Address{a},
		MessageID: "none@invalid", UTF8Headers: c.utf8}).Message()
	return err == nil
}

// writableContentID reports whether id can be written in Content-ID.
func writableContentID(id string) bool {
	if strings.ContainsFunc(id, func(r rune) bool {
		return r == '<' || r == '>' || unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return false
	}
	_, err := eml.NewField("Content-ID", "<"+id+">")
	return err == nil
}
