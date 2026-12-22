package mbox

import (
	"bytes"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

type headerFacts struct {
	end    int64 // past the empty line
	length int64 // the Content-Length to try, -1 for none
}

// header reads the header block of m's message for the fields a mail program
// keeps its notes in.
func (p *parser) header(m *Message, report func(item.Code, int64)) (headerFacts, error) {
	facts := headerFacts{length: -1}
	limit := p.f.size
	if maxBytes := int64(p.f.c.limits.MaxHeaderBytes); maxBytes < limit-m.MessageOffset {
		limit = m.MessageOffset + maxBytes
	}
	var (
		name      string
		value     []byte
		length    int64 = -1
		ambiguous bool
		fieldAt   int64
	)
	finish := func() {
		if name == "" {
			return
		}
		if name == "content-length" {
			n, err := strconv.ParseUint(string(bytes.TrimSpace(value)), 10, 63)
			switch {
			case err != nil:
			case length < 0:
				length = int64(n)
			case length != int64(n) && !ambiguous:
				ambiguous = true
				report(DefectAmbiguousContentLength, fieldAt)
			}
		} else {
			m.note(name, value)
		}
		name = ""
	}
	for at := m.MessageOffset; at < limit; {
		end, long, err := p.w.lineEnd(at, int(limit-at), false)
		if err != nil {
			return facts, err
		}
		if long || end > limit {
			break
		}
		line, err := p.w.bytes(at, int(end-at))
		if err != nil {
			return facts, err
		}
		if isEmptyLine(line) {
			finish()
			facts.end, facts.length = end, length
			break
		}
		switch {
		case line[0] == ' ' || line[0] == '\t':
			if name != "" {
				value = append(value, trimEOL(line)...)
			}
		case bytes.HasPrefix(line, from) && isEnvelope(line):
			at = limit
			continue
		default:
			finish()
			if i := bytes.IndexByte(line, ':'); i > 0 {
				if name = noted(bytes.TrimRight(line[:i], " \t")); name != "" {
					value = append(value[:0], trimEOL(line[i+1:])...)
					fieldAt = at
				}
			}
		}
		at = end
	}
	finish()
	m.HeaderContentLength = length
	return facts, nil
}

var notedNames = []string{"content-length", "status", "x-status", "x-gmail-labels", "x-gm-thrid", "x-keywords"}

// noted returns the field's name in lower case if it is one that is read.
func noted(name []byte) string {
	for _, n := range notedNames {
		if len(n) == len(name) && strings.EqualFold(n, string(name)) {
			return n
		}
	}
	return ""
}

func (m *Message) note(name string, value []byte) {
	text := func() string { return charset.DecodeUnknown(bytes.TrimSpace(value)) }
	switch name {
	case "status":
		m.Status = text()
		if strings.ContainsRune(m.Status, 'R') {
			m.Flags |= item.FlagSeen
		}
	case "x-status":
		m.XStatus = text()
		for _, c := range m.XStatus {
			switch c {
			case 'A':
				m.Flags |= item.FlagAnswered
			case 'F':
				m.Flags |= item.FlagFlagged
			case 'D':
				m.Flags |= item.FlagDeleted
			case 'T':
				m.Flags |= item.FlagDraft
			}
		}
	case "x-gm-thrid":
		m.GmailThreadID = text()
	case "x-gmail-labels":
		m.GmailLabels = append(m.GmailLabels[:0], labels(value)...)
	case "x-keywords":
		m.Keywords = strings.FieldsFunc(text(), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	}
}

// labels splits a comma-separated list in which a label holding a comma is
// quoted, and decodes encoded words.
func labels(value []byte) []string {
	var out []string
	var label []byte
	quoted := false
	add := func() {
		if l := bytes.TrimSpace(label); len(l) > 0 {
			s, _ := eml.DecodeWords(l)
			out = append(out, s)
		}
		label = label[:0]
	}
	for i := 0; i < len(value); i++ {
		switch c := value[i]; {
		case c == '"':
			quoted = !quoted
		case c == '\\' && quoted && i+1 < len(value):
			i++
			label = append(label, value[i])
		case c == ',' && !quoted:
			add()
		default:
			label = append(label, c)
		}
	}
	add()
	return out
}
