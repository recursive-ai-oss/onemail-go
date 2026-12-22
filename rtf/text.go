package rtf

import (
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
)

// fontInfo is one entry of a font table.
type fontInfo struct {
	charset int // \fcharset, or -1
	cpg     int // \cpg, or 0
	name    []byte
}

// documentFonts is what the header of a document says about code pages.
type documentFonts struct {
	ansicpg, implied int
	deff             int
	hasDeff          bool
	fonts            map[int]*fontInfo
	defining         *fontInfo
}

// header takes the control words that set the document's code page and
// default font.
func (d *documentFonts) header(tok *Token) bool {
	switch string(tok.Name) {
	case "ansicpg":
		d.ansicpg = int(tok.Param)
	case "ansi":
		d.implied = 1252
	case "mac":
		d.implied = 10000
	case "pc":
		d.implied = 437
	case "pca":
		d.implied = 850
	case "deff":
		d.deff, d.hasDeff = int(tok.Param), true
	default:
		return false
	}
	return true
}

// table takes a control word inside the font table.
func (d *documentFonts) table(tok *Token) {
	switch string(tok.Name) {
	case "f":
		if d.fonts == nil {
			d.fonts = map[int]*fontInfo{}
		}
		d.defining = &fontInfo{charset: -1}
		d.fonts[int(tok.Param)] = d.defining
	case "fcharset":
		if d.defining != nil && tok.HasParam {
			d.defining.charset = int(tok.Param)
		}
	case "cpg":
		if d.defining != nil {
			d.defining.cpg = int(tok.Param)
		}
	}
}

func (d *documentFonts) defaultCodePage() int {
	switch {
	case d.ansicpg > 0:
		return d.ansicpg
	case d.implied > 0:
		return d.implied
	}
	return 1252
}

// font returns the entry of font n, where n < 0 means none has been chosen.
func (d *documentFonts) font(n int) *fontInfo {
	if n < 0 {
		if !d.hasDeff {
			return nil
		}
		n = d.deff
	}
	return d.fonts[n]
}

// codePage returns the code page of text in font n. zero is the page that
// \fcharset0 stands for, or 0 for the document's own.
func (d *documentFonts) codePage(n, zero int) int {
	f := d.font(n)
	if f == nil {
		return d.defaultCodePage()
	}
	if f.cpg > 0 {
		return f.cpg
	}
	if f.charset == 0 && zero > 0 {
		return zero
	}
	if cp := charsetCodePages[f.charset]; cp != 0 {
		return cp
	}
	return d.defaultCodePage()
}

// The code pages of the \fcharset values (RTF 1.9.1, font table).
var charsetCodePages = map[int]int{
	2: 42, 77: 10000, 78: 10001, 79: 10003, 80: 10008, 81: 10002, 83: 10005, 84: 10004, 85: 10006,
	86: 10081, 87: 10021, 88: 10029, 89: 10007, 128: 932, 129: 949, 130: 1361, 134: 936, 136: 950,
	161: 1253, 162: 1254, 163: 1258, 177: 1255, 178: 1256, 186: 1257, 204: 1251, 222: 874,
	238: 1250, 254: 437, 255: 850,
}

// runKey is what text must have in common to be decoded and emitted together.
type runKey struct {
	f    charFormat
	link int
	dest destination
}

// assembler turns the bytes and UTF-16 units of a document into strings. Bytes
// are collected while they share a code page and key, so that a two-byte
// character split over two escapes comes out whole.
type assembler struct {
	emit    func(s string, k runKey)
	lookup  func(int) (func([]byte) string, bool)
	fonts   *documentFonts
	defects *defects

	raw  []byte
	page int
	key  runKey

	high    rune // a high surrogate waiting for its pair
	highAt  int
	highKey runKey

	decoders map[int]func([]byte) string
}

func defaultCodePages(cp int) (func([]byte) string, bool) {
	e, ok := charset.CodePage(cp)
	if !ok {
		return nil, false
	}
	return func(b []byte) string {
		s, _ := e.Decode(b)
		return s
	}, true
}

func (a *assembler) decoder(cp, at int) func([]byte) string {
	if f := a.decoders[cp]; f != nil {
		return f
	}
	lookup := a.lookup
	if lookup == nil {
		lookup = defaultCodePages
	}
	f, ok := lookup(cp)
	if !ok {
		a.defects.add(DefectAmbiguousUnknownCodePage, at)
		if f, ok = lookup(a.fonts.defaultCodePage()); !ok {
			f = func(b []byte) string {
				s, _ := charset.Windows1252.Decode(b)
				return s
			}
		}
	}
	if a.decoders == nil {
		a.decoders = map[int]func([]byte) string{}
	}
	// A document can name any number of pages; keep only a few.
	if len(a.decoders) < 64 {
		a.decoders[cp] = f
	}
	return f
}

// bytes adds text in a code page. at is its offset in the document.
func (a *assembler) bytes(b []byte, cp int, k runKey, at int) {
	a.lone()
	if len(a.raw) > 0 && (cp != a.page || k != a.key) {
		a.flushBytes(at)
	}
	a.raw, a.page, a.key = append(a.raw, b...), cp, k
}

func (a *assembler) flushBytes(at int) {
	if len(a.raw) == 0 {
		return
	}
	s := a.decoder(a.page, at)(a.raw)
	a.raw = a.raw[:0]
	a.emit(s, a.key)
}

// str adds characters that need no decoding.
func (a *assembler) str(s string, k runKey, at int) {
	a.flushBytes(at)
	a.lone()
	a.emit(s, k)
}

// unit adds the UTF-16 unit of a \u control word.
func (a *assembler) unit(u uint16, k runKey, at int) {
	a.flushBytes(at)
	r := rune(u)
	if a.high != 0 && r >= 0xdc00 && r < 0xe000 {
		pair := utf16.DecodeRune(a.high, r)
		a.high = 0
		a.emit(string(pair), k)
		return
	}
	a.lone()
	switch {
	case r >= 0xd800 && r < 0xdc00:
		a.high, a.highAt, a.highKey = r, at, k
	case utf16.IsSurrogate(r):
		a.defects.add(DefectLoneSurrogate, at)
		a.emit(string(utf8.RuneError), k)
	default:
		a.emit(string(r), k)
	}
}

// lone replaces a high surrogate that no low one followed.
func (a *assembler) lone() {
	if a.high != 0 {
		a.high = 0
		a.defects.add(DefectLoneSurrogate, a.highAt)
		a.emit(string(utf8.RuneError), a.highKey)
	}
}

func (a *assembler) flush(at int) {
	a.flushBytes(at)
	a.lone()
}

// The control words that stand for one character (MS-OXRTFEX section
// 2.2.3.2).
func wordCharacter(name []byte) string {
	switch string(name) {
	case "tab":
		return "\t"
	case "lquote":
		return "\u2018"
	case "rquote":
		return "\u2019"
	case "ldblquote":
		return "\u201c"
	case "rdblquote":
		return "\u201d"
	case "bullet":
		return "\u2022"
	case "endash":
		return "\u2013"
	case "emdash":
		return "\u2014"
	case "enspace":
		return "\u2002"
	case "emspace":
		return "\u2003"
	case "qmspace":
		return "\u2005"
	case "zwj":
		return "\u200d"
	case "zwnj":
		return "\u200c"
	case "ltrmark":
		return "\u200e"
	case "rtlmark":
		return "\u200f"
	}
	return ""
}
