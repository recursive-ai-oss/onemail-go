package rtf

import (
	"strings"

	"recursiveai.org/go/onemail/item"
)

// Kind says what an RTF document wraps.
type Kind uint8

// The kinds.
const (
	// KindNone is a document that wraps nothing: it was written as RTF, or is
	// not RTF at all.
	KindNone Kind = iota
	// KindHTML is HTML wrapped in RTF (\fromhtml1).
	KindHTML
	// KindText is plain text wrapped in RTF (\fromtext).
	KindText
)

// String returns "none", "html" or "plain-text".
func (k Kind) String() string {
	switch k {
	case KindHTML:
		return "html"
	case KindText:
		return "plain-text"
	}
	return "none"
}

// Detect reports what a document wraps, by the rule of MS-OXRTFEX section
// 2.2.3.1: it starts "{\rtf", and \fromhtml1 or \fromtext is among its first
// ten tokens, all of them group starts and control words.
func Detect(data []byte) Kind {
	k, _ := detect(data)
	return k
}

func detect(data []byte) (kind Kind, isRTF bool) {
	t := Tokenizer{data: data, maxDepth: 10, defects: defects{max: 1}}
	for n := 0; n < 10; n++ {
		tok, ok := t.Next()
		if !ok || tok.Kind != GroupStart && tok.Kind != ControlWord {
			break
		}
		name := string(tok.Name)
		switch {
		case n == 0 && tok.Kind != GroupStart:
			return KindNone, false
		case n == 1:
			if name != "rtf" {
				return KindNone, false
			}
			isRTF = true
		case name == "fromhtml" && tok.HasParam && tok.Param == 1:
			return KindHTML, isRTF
		case name == "fromtext":
			return KindText, isRTF
		}
	}
	return KindNone, isRTF
}

// Encapsulated is the content [Deencapsulate] found.
type Encapsulated struct {
	Kind Kind
	// Text is the HTML or plain text, with lines ending in CR LF.
	Text string
	// CodePage is the document's own code page, 1252 when it states none.
	CodePage int
	Defects  []item.Defect
}

type destination uint8

const (
	destBody destination = iota
	destSkip
	destTag // the content of \htmltag
	destFontTable
	destColorTable
	destStyles
	destListTable
	destOverrides
	destInstruction
	destPicture
	destPictureProperties
	destShape
	destShapeName
	destShapeValue
	destObject
	destOldList
)

// Destinations that hold no text of the body.
func bodyless(name []byte) bool {
	switch string(name) {
	case "colortbl", "stylesheet", "info", "pict", "object", "header", "headerl", "headerr", "headerf",
		"footer", "footerl", "footerr", "footerf", "footnote", "fldinst", "listtable", "listoverridetable",
		"pn", "bkmkstart", "bkmkend", "xe", "tc", "annotation", "filetbl", "revtbl", "private", "template":
		return true
	}
	return false
}

// Deencapsulate returns the HTML or plain text that a document wraps, following
// MS-OXRTFEX sections 2.2.3.2 and 2.2.3.3.
//
// For a document that wraps nothing Kind is [KindNone] and Defects says so;
// use [ToHTML] on it. The error is [ErrFormat] when data is not RTF.
func Deencapsulate(data []byte, opts ...Option) (Encapsulated, error) {
	o := newOptions(opts)
	d := defects{max: o.limits.MaxDefects}
	kind, isRTF := detect(data)
	r := Encapsulated{Kind: kind, CodePage: 1252}
	if !isRTF {
		d.add(DefectNotRTF, 0)
		r.Defects = d.list
		return r, ErrFormat
	}
	if kind == KindNone {
		d.add(DefectNotEncapsulated, 0)
		r.Defects = d.list
		return r, nil
	}

	type state struct {
		dest destination
		off  bool // under \htmlrtf
		uc   int
		font int
	}
	var (
		fonts        documentFonts
		out          strings.Builder
		stack        []state
		st           = state{uc: 1, font: -1}
		skip         int // fallback characters of \u still to drop
		opened, star bool
		textHTMLRTF  bool
	)
	tz := newTokenizer(data, &o)
	tz.defects = defects{max: o.limits.MaxDefects}
	a := assembler{
		emit:  func(s string, _ runKey) { out.WriteString(s) },
		fonts: &fonts, lookup: o.codePages, defects: &d,
	}
	live := func() bool { return st.dest == destTag || st.dest == destBody && !(st.off && kind == KindHTML) }
	page := func() int {
		if st.dest == destTag {
			return fonts.defaultCodePage()
		}
		return fonts.codePage(st.font, 1252)
	}
	at := 0
	for {
		tok, ok := tz.Next()
		if !ok {
			break
		}
		at = tok.Start
		switch tok.Kind {
		case GroupStart:
			stack = append(stack, st)
			skip, opened, star = 0, true, false
			continue
		case GroupEnd:
			skip, opened, star = 0, false, false
			if len(stack) > 0 {
				st, stack = stack[len(stack)-1], stack[:len(stack)-1]
			}
		}
		if tok.Kind == GroupEnd {
			if len(stack) == 0 {
				break // anything after the document's group is ignored
			}
			continue
		}
		if opened && tok.Kind == ControlSymbol && tok.Name[0] == '*' {
			opened, star = false, true
			continue
		}
		opened = false
		if star {
			star = false
			if tok.Kind == ControlWord {
				if string(tok.Name) == "htmltag" && kind == KindHTML && st.dest != destSkip {
					st.dest, st.off = destTag, false
				} else {
					st.dest = destSkip
				}
				continue
			}
		}
		if skip > 0 {
			if tok.Kind != Text {
				if tok.Kind != Binary { // \binN and its data are one
					skip-- // RTF 1.9.1: a control word or symbol counts as one character
				}
				continue
			}
			n := min(skip, len(tok.Data))
			skip -= n
			tok.Data = tok.Data[n:]
			if len(tok.Data) == 0 {
				continue
			}
		}
		switch tok.Kind {
		case ControlWord:
			if st.dest == destFontTable {
				fonts.table(&tok)
				continue
			}
			if fonts.header(&tok) {
				continue
			}
			switch name := string(tok.Name); name {
			case "htmlrtf":
				if kind == KindHTML {
					st.off = !tok.HasParam || tok.Param != 0
				} else if !textHTMLRTF {
					textHTMLRTF = true
					d.add(DefectAmbiguousHTMLRTFInPlainText, at)
				}
			case "uc":
				if tok.HasParam && tok.Param >= 0 {
					st.uc = int(tok.Param)
				} else {
					st.uc = 1
				}
			case "u":
				if tok.HasParam {
					if live() {
						a.unit(uint16(tok.Param), runKey{}, at)
					}
					skip = st.uc
				}
			case "f":
				st.font = int(tok.Param)
			case "fonttbl":
				if st.dest == destBody {
					st.dest = destFontTable
				}
			case "par", "line":
				if live() {
					a.str("\r\n", runKey{}, at)
				}
			default:
				if st.dest == destBody && bodyless(tok.Name) {
					st.dest = destSkip
				} else if c := wordCharacter(tok.Name); c != "" && live() {
					a.str(c, runKey{}, at)
				}
			}
		case ControlSymbol:
			if !live() {
				continue
			}
			switch tok.Name[0] {
			case '{', '}', '\\':
				a.str(string(tok.Name), runKey{}, at)
			case '~':
				a.str("\u00a0", runKey{}, at)
			case '_':
				if st.dest == destTag {
					a.str("\u00ad", runKey{}, at)
				} else {
					a.str("\u2011", runKey{}, at)
				}
			case '\r', '\n':
				a.str("\r\n", runKey{}, at)
			}
		case HexEscape:
			if live() {
				a.bytes([]byte{tok.Value}, page(), runKey{}, at)
			}
		case Text:
			if live() {
				a.bytes(tok.Data, page(), runKey{}, at)
			}
		}
	}
	a.flush(at)
	r.Text, r.CodePage = out.String(), fonts.defaultCodePage()
	d.merge(tz.Defects())
	r.Defects = d.list
	return r, nil
}
