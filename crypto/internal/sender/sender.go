// Package sender holds what the signing and encryption packages share about the
// addresses of a message: who it says it is from, which addresses every reader
// of an encrypted message may learn, and which text of a certificate or key is
// fit to show. All of it is hostile input, and every doubt is answered no.
package sender

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onemail/eml"
)

const (
	// MaxAuthors is the most distinct author addresses that are compared, and
	// the most addresses of one certificate that are used.
	MaxAuthors = 100
	// maxFromBytes is the most From and Sender text read from one message.
	maxFromBytes = 64 << 10
)

// Authors collects the addresses a message says it is from. The zero value is
// empty.
type Authors struct {
	set     map[string]bool // folded
	bytes   int
	present bool
	unclear bool
}

// Add reads every From field of e, or every Sender field when there is no From.
// All fields count, so that a second From cannot hide behind the first.
func (a *Authors) Add(e *eml.Entity) {
	for _, name := range []string{"from", "sender"} {
		found := false
		for f := range e.Header.All() {
			if Fold(f.Name()) != name {
				continue
			}
			found, a.present = true, true
			a.field(f.Raw())
		}
		if found {
			return
		}
	}
}

func (a *Authors) field(raw []byte) {
	if a.unclear {
		return
	}
	a.bytes += len(raw)
	if a.bytes > maxFromBytes || hasControl(raw) {
		a.unclear = true
		return
	}
	list, defects := eml.ParseAddresses(raw)
	// A field that this reader understood only in part may name somebody else
	// to another one.
	for _, d := range defects {
		switch d.Code {
		case eml.DefectUnparsedAddressText, eml.DefectInvalidAddressSyntax, eml.DefectMissingAngleBrackets,
			eml.DefectMissingDomain, eml.DefectUnclosedAngle, eml.DefectUnterminatedQuote,
			eml.DefectAmbiguousAdjacentAngleAddrs, eml.DefectObsoleteRoute, eml.DefectTextLimitExceeded:
			a.unclear = true
			return
		}
	}
	n := 0
	add := func(addr string) {
		n++
		if a.set == nil {
			a.set = map[string]bool{}
		}
		a.set[Fold(addr)] = true
		if addr == "" || len(a.set) > MaxAuthors {
			a.unclear = true
		}
	}
	for _, m := range list {
		if !m.Group {
			add(m.Addr)
			continue
		}
		for _, g := range m.Members {
			add(g.Addr)
		}
	}
	// A From that names nobody matches nobody.
	if n == 0 {
		a.unclear = true
	}
}

// Present reports that there is a From or Sender field.
func (a *Authors) Present() bool { return a.present }

// CoveredBy reports whether the fields were understood and every author they
// name is one of addresses, ignoring ASCII case (RFC 8550 section 3). It is
// false when no author is named.
func (a *Authors) CoveredBy(addresses []string) bool {
	if a.unclear || len(a.set) == 0 {
		return false
	}
	found := 0
	named := make(map[string]bool, min(len(addresses), MaxAuthors))
	for _, s := range addresses[:min(len(addresses), MaxAuthors)] {
		if s = Fold(s); !named[s] {
			named[s] = true
			if a.set[s] {
				found++
			}
		}
	}
	return found == len(a.set)
}

// Fold lowers ASCII letters only: Unicode folding would equate other letters
// with ASCII ones.
func Fold(s string) string {
	i := strings.IndexFunc(s, func(r rune) bool { return 'A' <= r && r <= 'Z' })
	if i < 0 {
		return s
	}
	b := []byte(s)
	for ; i < len(b); i++ {
		if c := b[i]; 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// hasControl reports control bytes other than tabs and folding line endings,
// which some readers take for the end of a line or of the text.
func hasControl(raw []byte) bool {
	for i, c := range raw {
		switch {
		case c == '\t' || c == '\n':
		case c == '\r' && i+1 < len(raw) && raw[i+1] == '\n':
		case c < ' ' || c == 0x7F:
			return true
		}
	}
	return false
}

// Plain reports whether s is one ordinary mail address that can be put into a
// sentence: local@domain, without spaces, quoting, comments, control, invisible
// or direction-changing characters. Certificates and keys may hold any text
// where an address belongs, a whole sentence included.
func Plain(s string) bool {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || len(s) > 254 || !utf8.ValidString(s) {
		return false
	}
	return dotAtom(local, "!#$%&'*+-/=?^_`{|}~") && dotAtom(domain, "-_")
}

func dotAtom(s, punctuation string) bool {
	if s == "" || s[0] == '.' || s[len(s)-1] == '.' || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		switch {
		case r == '.' || r < utf8.RuneSelf && strings.ContainsRune(punctuation, r):
		// Some letters and marks draw nothing.
		case unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
			return false
		case !unicode.In(r, unicode.L, unicode.M, unicode.N):
			return false
		}
	}
	return true
}

// IsBcc reports whether name is that of a header field naming hidden
// recipients, which must not leave the sender.
func IsBcc(name string) bool {
	n := Fold(name)
	return n == "bcc" || n == "resent-bcc"
}

// Recipients reads the headers of a message about to be encrypted. hidden
// reports Bcc recipients; visible holds, folded, the addresses of From, Sender,
// To and Cc and their Resent forms, which every recipient may learn. One list of
// recipient certificates or keys is readable by all of them, so when hidden is
// set an entry of a shared list has to be one of the visible addresses.
func Recipients(headers ...*eml.Header) (visible map[string]bool, hidden bool) {
	visible = map[string]bool{}
	for _, h := range headers {
		for f := range h.All() {
			name := Fold(f.Name())
			if IsBcc(name) {
				hidden = hidden || len(strings.TrimSpace(string(f.Raw()))) > 0
				continue
			}
			switch strings.TrimPrefix(name, "resent-") {
			case "from", "sender", "to", "cc":
			default:
				continue
			}
			for _, m := range f.Addresses() {
				if !m.Group {
					visible[Fold(m.Addr)] = true
				}
				for _, g := range m.Members {
					visible[Fold(g.Addr)] = true
				}
			}
		}
	}
	delete(visible, "")
	return visible, hidden
}

// FieldLine writes a header field as it was, with CRLF line endings. The only
// line break it lets through is a fold, one followed by a space or tab (RFC
// 5322 section 2.2.3): any other CR or LF, and NUL, become a space, so that no
// value of a received field can start another field or end the header block.
func FieldLine(f eml.Field) []byte {
	var line []byte
	// Name reads bytes above ASCII as Latin-1; this puts them back.
	for _, r := range f.Name() {
		if r == '\r' || r == '\n' || r == 0 {
			r = '-'
		}
		line = append(line, byte(r))
	}
	line = append(line, ':')
	raw := f.Raw()
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; c {
		case '\r', '\n':
			end := i + 1
			if c == '\r' && end < len(raw) && raw[end] == '\n' {
				end++
			} else if c == '\r' {
				line = append(line, ' ')
				continue
			}
			if end < len(raw) && (raw[end] == ' ' || raw[end] == '\t') {
				line = append(line, '\r', '\n')
			} else {
				line = append(line, ' ')
			}
			i = end - 1
		case 0:
			line = append(line, ' ')
		default:
			line = append(line, c)
		}
	}
	return append(line, '\r', '\n')
}
