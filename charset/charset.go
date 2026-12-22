// Package charset converts between text and the character sets mail uses.
//
// It covers the labels of the WHATWG Encoding Standard (through
// recursiveai.org/go/onehtml/encoding) and what mail adds to them: UTF-7 and
// IMAP's modified UTF-7, UTF-32, the ISO-2022 family and HZ, the PC code pages,
// Johab, and Windows code page numbers.
//
// Decoding never fails: bytes a charset cannot map become U+FFFD and are
// reported as an [Issue]. Line endings are kept, and a byte order mark is kept
// as U+FEFF.
//
// [Lookup] finds an [Encoding] by its label and [CodePage] by its number;
// [DecodeUnknown] reads text that names none.
package charset

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onehtml/encoding"
)

// Issue is something a conversion had to repair or guess. A conversion reports
// each kind once, at the first place it happened.
type Issue struct {
	Kind IssueKind
	// Offset is a byte offset in the input of the conversion.
	Offset int
}

// IssueKind names an [Issue].
type IssueKind uint8

// The kinds of issue.
const (
	// InvalidBytes are bytes the charset does not map.
	InvalidBytes IssueKind = iota + 1
	// InvalidUTF7 is damaged UTF-7.
	InvalidUTF7
	// InvalidModifiedUTF7 is damaged modified UTF-7.
	InvalidModifiedUTF7
	// InvalidISO2022 is an escape, shift or byte the ISO-2022 or HZ variant
	// cannot take.
	InvalidISO2022
	// AmbiguousISO2022Repertoire is a character set the label does not
	// include; it was decoded all the same.
	AmbiguousISO2022Repertoire
	// UnsupportedCharacterSet is a designated set that cannot be decoded.
	UnsupportedCharacterSet
	// Unencodable is a character the charset lacks, written as "?".
	Unencodable
)

var issueNames = [...]string{"unknown", "invalid-bytes", "invalid-utf7", "invalid-modified-utf7",
	"invalid-iso2022", "ambiguous-iso2022-repertoire", "unsupported-character-set", "unencodable"}

// String returns the lower-case hyphenated name of the kind.
func (k IssueKind) String() string {
	if int(k) >= len(issueNames) {
		return issueNames[0]
	}
	return issueNames[k]
}

// issues collects each kind once.
type issues struct {
	list []Issue
	seen uint16
}

func (s *issues) add(k IssueKind, offset int) {
	if s.seen&(1<<k) == 0 {
		s.seen |= 1 << k
		s.list = append(s.list, Issue{k, offset})
	}
}

type method uint8

const (
	mUTF8 method = iota
	mWeb
	mUTF7
	mUTF16LE
	mUTF16BE
	mUTF32LE
	mUTF32BE
	mDOS
	mJohab
	mISO2022
	mHZ
)

// Encoding is one charset. Values are comparable; the zero value is UTF-8.
type Encoding struct {
	method method
	// page is the code page of a PC or ISO-2022 encoding.
	page int32
	// strict marks US-ASCII and ISO-8859-1 asked for by code page number or
	// name: they are decoded as windows-1252, as mail software does, but only
	// their own characters are written.
	strict uint16
	name   string
	web    encoding.Encoding
}

// The encodings most often named directly.
var (
	// UTF8 is UTF-8.
	UTF8 = Encoding{}
	// UTF7 is UTF-7 (RFC 2152).
	UTF7 = Encoding{method: mUTF7, name: "utf-7"}
	// Windows1252 is windows-1252, what mail software assumes for bytes that
	// are not UTF-8 and have no charset it knows.
	Windows1252 = Encoding{method: mWeb, name: "windows-1252", web: encoding.Windows1252}
)

// Name returns the name to write in a header, such as "shift_jis".
func (e Encoding) Name() string {
	if e.name == "" {
		return "utf-8"
	}
	return e.name
}

// String returns Name.
func (e Encoding) String() string { return e.Name() }

// iso2022Pages are the ISO-2022 and HZ variants, by code page number; the
// Japanese variants without one of their own use negative numbers.
var iso2022Pages = map[string]int{
	"iso-2022-jp": 50220, "csiso2022jp": 50220, "cp50220": 50220, "cp50221": 50221, "cp50222": 50222,
	"iso-2022-jp-1": -1, "iso-2022-jp-2": -2, "iso-2022-jp-3": -3,
	"iso-2022-kr": 50225, "csiso2022kr": 50225,
}

func iso2022(page int) Encoding {
	var name string
	switch page {
	case 50220:
		name = "iso-2022-jp"
	case -1, -2, -3:
		name = "iso-2022-jp-" + strconv.Itoa(-page)
	case 50225:
		name = "iso-2022-kr"
	default:
		name = "cp" + strconv.Itoa(page)
	}
	return Encoding{method: mISO2022, page: int32(page), name: name}
}

func dos(page int) (Encoding, bool) {
	if page == 858 || dosTables[page] != nil {
		return Encoding{method: mDOS, page: int32(page), name: "cp" + strconv.Itoa(page)}, true
	}
	return Encoding{}, false
}

func web(label string) (Encoding, bool) {
	w, ok := encoding.Lookup(label)
	if !ok {
		return Encoding{}, false
	}
	name := strings.ToLower(w.Name())
	switch name {
	case "replacement":
		return Encoding{}, false
	case "utf-8":
		return UTF8, true
	case "utf-16le":
		return Encoding{method: mUTF16LE, name: name}, true
	case "utf-16be":
		return Encoding{method: mUTF16BE, name: name}, true
	case "iso-2022-jp":
		return iso2022(50220), true
	case "gbk":
		// The label says which of the two names to write.
		if strings.Contains(label, "2312") {
			name = "gb2312"
		}
	case "euc-kr":
		if strings.Contains(label, "5601") {
			name = "ks_c_5601-1987"
		}
	}
	return Encoding{method: mWeb, name: name, web: w}, true
}

// Lookup returns the encoding a label names, ignoring ASCII case and
// surrounding white space. ok is false for a label it does not know, the empty
// label included, and for the labels the Encoding Standard refuses to decode.
func Lookup(label string) (e Encoding, ok bool) {
	label = strings.ToLower(strings.Trim(label, " \t\r\n\f"))
	if len(label) > 64 {
		return Encoding{}, false
	}
	short := strings.TrimPrefix(strings.TrimPrefix(label, "x-"), "windows-")
	switch label {
	case "utf-7", "utf7", "unicode-1-1-utf-7", "csunicode11utf7", "x-unicode-2-0-utf-7":
		return UTF7, true
	case "utf-32", "utf32", "utf-32le":
		return Encoding{method: mUTF32LE, name: "utf-32le"}, true
	case "utf-32be":
		return Encoding{method: mUTF32BE, name: "utf-32be"}, true
	case "hz-gb-2312", "hz":
		return Encoding{method: mHZ, name: "hz-gb-2312"}, true
	case "johab", "ks_c_5601-1992":
		return Encoding{method: mJohab, name: "johab"}, true
	case "iso-8859-1", "latin1":
		return Encoding{method: mWeb, name: "iso-8859-1", web: encoding.Windows1252, strict: 0x100}, true
	case "us-ascii", "ascii":
		return Encoding{method: mWeb, name: "us-ascii", web: encoding.Windows1252, strict: 0x80}, true
	}
	if p, ok := iso2022Pages[label]; ok {
		return iso2022(p), true
	}
	if p, ok := iso2022Pages[short]; ok {
		return iso2022(p), true
	}
	for _, prefix := range []string{"cp", "ibm", "ibm00", "windows-", "codepage-"} {
		if digits, found := strings.CutPrefix(label, prefix); found {
			if n, err := strconv.Atoi(digits); err == nil {
				if e, ok := dos(n); ok {
					return e, true
				}
			}
		}
	}
	if e, ok := web(label); ok {
		return e, true
	}
	for _, prefix := range []string{"cp", "windows-", "codepage-"} {
		if digits, found := strings.CutPrefix(label, prefix); found {
			if n, err := strconv.Atoi(digits); err == nil {
				return CodePage(n)
			}
		}
	}
	return Encoding{}, false
}

var pageLabels = map[int]string{
	874: "windows-874", 932: "shift_jis", 936: "gb2312", 949: "ks_c_5601-1987", 950: "big5",
	10000: "macintosh", 10007: "x-mac-cyrillic", 20866: "koi8-r", 21866: "koi8-u",
	28592: "iso-8859-2", 28593: "iso-8859-3", 28594: "iso-8859-4", 28595: "iso-8859-5", 28596: "iso-8859-6",
	28597: "iso-8859-7", 28598: "iso-8859-8", 28599: "iso-8859-9", 28600: "iso-8859-10", 28601: "tis-620",
	28603: "iso-8859-13", 28604: "iso-8859-14", 28605: "iso-8859-15", 28606: "iso-8859-16",
	38598: "iso-8859-8-i", 51932: "euc-jp", 51949: "euc-kr", 54936: "gb18030",
}

// CodePage returns the encoding of a Windows code page number, as MAPI
// properties state one.
func CodePage(n int) (e Encoding, ok bool) {
	switch n {
	case 65001:
		return UTF8, true
	case 65000:
		return UTF7, true
	case 1200:
		return Encoding{method: mUTF16LE, name: "utf-16le"}, true
	case 1201:
		return Encoding{method: mUTF16BE, name: "utf-16be"}, true
	case 12000:
		return Encoding{method: mUTF32LE, name: "utf-32le"}, true
	case 12001:
		return Encoding{method: mUTF32BE, name: "utf-32be"}, true
	case 1361:
		return Encoding{method: mJohab, name: "johab"}, true
	case 52936:
		return Encoding{method: mHZ, name: "hz-gb-2312"}, true
	case 50220, 50221, 50222, 50225:
		return iso2022(n), true
	case 20127:
		return Lookup("us-ascii")
	case 28591:
		return Lookup("iso-8859-1")
	}
	if n >= 1250 && n <= 1258 {
		return web("windows-" + strconv.Itoa(n))
	}
	if e, ok := dos(n); ok && n != 866 {
		return e, true
	}
	if n == 866 {
		return web("ibm866")
	}
	if label, ok := pageLabels[n]; ok {
		return web(label)
	}
	return Encoding{}, false
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// Decode converts bytes to text.
func (e Encoding) Decode(b []byte) (string, []Issue) {
	var s issues
	var out string
	switch e.method {
	case mUTF8:
		if utf8.Valid(b) {
			return string(b), nil
		}
		s.add(InvalidBytes, firstInvalid(b))
		out = string(encoding.UTF8.NewDecoder(encoding.WithBOMSniffing(false)).Bytes(b))
	case mWeb:
		if isASCII(b) {
			return string(b), nil
		}
		out = decodeWeb(e.web, b, 0, &s, InvalidBytes)
	case mUTF7:
		out = decodeUTF7(b, &s)
	case mUTF16LE, mUTF16BE:
		out = decodeUTF16(b, e.method == mUTF16BE, &s)
	case mUTF32LE, mUTF32BE:
		out = decodeUTF32(b, e.method == mUTF32BE, &s)
	case mDOS:
		out = decodeDOS(int(e.page), b, &s)
	case mJohab:
		out = decodeJohab(b, &s)
	case mISO2022:
		out = decodeISO2022(int(e.page), b, &s)
	case mHZ:
		out = decodeHZ(b, &s)
	}
	return out, s.list
}

// DecodeUnknown decodes bytes whose charset is missing or unknown: as UTF-8
// when they are valid UTF-8, and as windows-1252 otherwise.
func DecodeUnknown(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	text, _ := Windows1252.Decode(b)
	return text
}

func firstInvalid(b []byte) int {
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && n == 1 {
			return i
		}
		i += n
	}
	return 0
}

var replacement = []byte("\uFFFD")

// decodeWeb decodes with an Encoding Standard decoder; base is added to the
// offset of an issue.
func decodeWeb(w encoding.Encoding, b []byte, base int, s *issues, kind IssueKind) string {
	out := w.NewDecoder(encoding.WithBOMSniffing(false)).Bytes(b)
	if bytes.Contains(out, replacement) {
		// The character may have been in the input, and only the full decoding
		// tells which, and where.
		res, err := w.Decode(b, encoding.WithBOMSniffing(false))
		switch {
		case err != nil:
			s.add(kind, base)
		case res.Errors > 0:
			s.add(kind, base+res.Offsets.ByteOffset(strings.IndexRune(res.Text, utf8.RuneError)))
		}
	}
	return string(out)
}

// Encode converts text to bytes. A character the charset lacks is written as
// "?" and reported.
func (e Encoding) Encode(text string) ([]byte, []Issue) {
	var s issues
	var out []byte
	switch e.method {
	case mUTF8:
		out = []byte(text)
	case mWeb:
		out = encodeWeb(e.web, text, int(e.strict), &s)
	case mUTF7:
		out = encodeUTF7(text)
	case mUTF16LE, mUTF16BE:
		out = encodeUTF16(text, e.method == mUTF16BE)
	case mUTF32LE, mUTF32BE:
		out = encodeUTF32(text, e.method == mUTF32BE)
	case mDOS:
		out = encodeDOS(int(e.page), text, &s)
	case mJohab:
		out = encodeJohab(text, &s)
	case mISO2022:
		out = encodeISO2022(int(e.page), text, &s)
	case mHZ:
		out = encodeHZ(text, &s)
	}
	return out, s.list
}

// encodeWeb writes text with an Encoding Standard encoder. limit, when not
// zero, is the first character the charset lacks.
func encodeWeb(w encoding.Encoding, text string, limit int, s *issues) []byte {
	if limit == 0 {
		// The encoder writes a character it lacks as "&#n;", so output with no
		// more ampersands than the text has lost nothing.
		out := w.Encode(text)
		if bytes.Count(out, []byte("&#")) == strings.Count(text, "&#") {
			return out
		}
	}
	out := make([]byte, 0, len(text))
	for i, r := range text {
		switch {
		case r < 0x80:
			out = append(out, byte(r))
			continue
		case limit != 0 && int(r) >= limit:
		case limit != 0:
			out = append(out, byte(r))
			continue
		default:
			if enc := w.Encode(string(r)); !bytes.HasPrefix(enc, []byte("&#")) {
				out = append(out, enc...)
				continue
			}
		}
		s.add(Unencodable, i)
		out = append(out, '?')
	}
	return out
}
