package openpgp

import (
	"bytes"
	"unicode/utf8"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/crypto/internal/bound"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

const (
	beginSigned    = "-----BEGIN PGP SIGNED MESSAGE-----"
	beginSignature = "-----BEGIN PGP SIGNATURE-----"
	endSignature   = "-----END PGP SIGNATURE-----"
	beginMessage   = "-----BEGIN PGP MESSAGE-----"
	endMessage     = "-----END PGP MESSAGE-----"
)

// inline is an armored block found in a text body.
type inline struct {
	signed  bool // cleartext signature framework
	block   []byte
	outside bool // other text surrounds it
	quoted  bool
	html    bool
}

func nextLine(data []byte) (line, rest []byte) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return data[:i+1], data[i+1:]
	}
	return data, nil
}

func trimLine(line []byte) []byte { return bytes.TrimRight(line, " \t\r\n") }

// findInline returns the first armored message in the text, or nil. A block
// starts at the beginning of a line. A block whose lines all carry a quote
// prefix counts only when the text holds nothing else: beside other words it is
// a quotation of an old message, not this one.
func findInline(data []byte, html bool) *inline {
	rest := data
	before := false
	for len(rest) > 0 {
		line, after := nextLine(rest)
		t := trimLine(line)
		if s := string(t); s == beginSigned || s == beginMessage {
			b := &inline{signed: s == beginSigned, html: html, outside: before}
			n := blockLength(rest, b.signed)
			b.block = rest[:n]
			if len(bytes.TrimSpace(rest[n:])) > 0 {
				b.outside = true
			}
			return b
		}
		if len(t) > 0 {
			before = true
		}
		rest = after
	}
	if html {
		return nil
	}
	return findQuoted(data)
}

// blockLength returns the length of the block that data starts with; all of
// data when it is cut short.
func blockLength(data []byte, signed bool) int {
	end := endMessage
	if signed {
		end = endSignature
	}
	rest, inSignature := data, !signed
	for len(rest) > 0 {
		line, after := nextLine(rest)
		switch s := string(trimLine(line)); {
		case !inSignature:
			inSignature = s == beginSignature
		case s == end:
			return len(data) - len(after)
		}
		rest = after
	}
	return len(data)
}

// findQuoted reads a text that is one quoted block.
func findQuoted(data []byte) *inline {
	data = bytes.TrimLeft(data, "\r\n")
	line, _ := nextLine(data)
	i := 0
	for i < len(line) && (line[i] == '>' || line[i] == '|' || line[i] == ' ' || line[i] == '\t') {
		i++
	}
	prefix := line[:i]
	if len(bytes.TrimSpace(prefix)) == 0 {
		return nil
	}
	bare := bytes.TrimRight(prefix, " \t")
	var out []byte
	for rest := data; len(rest) > 0; {
		line, after := nextLine(rest)
		switch {
		case bytes.HasPrefix(line, prefix):
			out = append(out, line[len(prefix):]...)
		case bytes.HasPrefix(line, bare) && len(trimLine(line[len(bare):])) == 0:
			out = append(out, line[len(bare):]...)
		case len(trimLine(line)) == 0 && len(bytes.TrimSpace(after)) == 0:
		default:
			return nil
		}
		rest = after
	}
	first, _ := nextLine(out)
	s := string(trimLine(first))
	if s != beginSigned && s != beginMessage {
		return nil
	}
	b := &inline{signed: s == beginSigned, quoted: true}
	n := blockLength(out, b.signed)
	if len(bytes.TrimSpace(out[n:])) > 0 {
		return nil
	}
	b.block = out[:n]
	return b
}

// inline opens an inline block, trying the repairs that transports make
// necessary until one reading verifies or decrypts.
func (o *opener) inline(l *Layer, e *eml.Entity, found *inline) (*eml.Message, error) {
	data, _, err := readLimited(e.Content(), o.cfg.limits.inline())
	if err != nil {
		return nil, readError{err}
	}
	ct, params := e.ContentType()
	label := params.Get("charset")
	var text []byte
	best := o.readInline(l, found)
	text = best.text
	if !best.ok() {
		type repair struct {
			data []byte
			code item.Code
		}
		var repairs []repair
		if decoded := quotedPrintable(data); decoded != nil && !bytes.Equal(decoded, data) {
			repairs = append(repairs, repair{decoded, DefectQuotedPrintableRepaired})
		}
		if enc, ok := charset.Lookup(label); ok {
			if s, _ := enc.Decode(data); s != string(data) {
				repairs = append(repairs, repair{[]byte(s), DefectCharsetReencoded})
			}
		}
		for _, r := range repairs {
			b := findInline(r.data, ct == "text/html")
			if b == nil {
				continue
			}
			try := &Layer{Entity: e, CoveredOffset: -1, Protection: pgp.NotEncrypted}
			if got := o.readInline(try, b); got.ok() {
				*l, found, text = *try, b, got.text
				l.add(r.code)
				if r.code == DefectCharsetReencoded {
					label = "utf-8"
				}
				break
			}
		}
	}
	if found.outside {
		l.add(DefectTextOutsideArmor)
	}
	if found.quoted {
		l.add(DefectQuotePrefixRemoved)
	}
	if found.html {
		l.add(DefectInlineHTML)
	}
	if text == nil {
		return nil, nil
	}
	if found.signed && !utf8.Valid(text) {
		l.add(DefectCharsetUnsigned)
	}
	switch {
	case utf8.Valid(text):
		label = "utf-8"
	case !token(label):
		label = "windows-1252"
	}
	// What was signed or encrypted is text (RFC 9580 section 7), whatever the
	// unprotected part around it calls itself: it is never markup.
	head := "Content-Type: text/plain; charset=" + label + "\r\n"
	plain := toCRLF(text)
	if !sevenBit(plain) {
		head += "Content-Transfer-Encoding: 8bit\r\n"
	}
	m, source, err := bound.Parse([]byte(head+"\r\n"), plain)
	o.source = source
	if err != nil {
		return nil, readError{err}
	}
	return m, nil
}

func token(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for _, c := range []byte(s) {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

type reading struct {
	status Status
	// text is the content of a reading that is whole.
	text []byte
}

func (r reading) ok() bool { return r.status == StatusValid || r.status == StatusDecrypted }

func (o *opener) readInline(l *Layer, b *inline) reading {
	if !b.signed {
		l.Kind = InlineMessage
		data, err := o.dearmor(b.block)
		if err != nil {
			l.fail(statusOf(err), err)
			return reading{status: l.Status}
		}
		l.Protection = pgp.ProtectionNone
		text := o.message(l, data, true)
		if text == nil {
			return reading{status: l.Status}
		}
		return reading{l.Status, text.Bytes()}
	}
	l.Kind = InlineSigned
	if int64(len(b.block)) > o.cfg.limits.armored() {
		l.fail(StatusLimitExceeded, errArmored)
		return reading{status: l.Status}
	}
	var out bytes.Buffer
	res, err := pgp.VerifyCleartext(&out, bytes.NewReader(b.block), o.verifyOptions())
	if res == nil {
		l.fail(statusOf(err), err)
		return reading{status: l.Status}
	}
	o.judged(l, res.Signatures, StatusValid)
	if err != nil && l.OK() {
		l.fail(statusOf(err), err)
	}
	text := out.Bytes()
	if !l.OK() {
		// Read without believing it, to be shown with a warning.
		var sigs []*packet.Signature
		if text, sigs, err = pgp.SplitCleartext(bytes.NewReader(b.block), o.verify.Limits); err != nil || len(sigs) == 0 {
			text = nil
		}
	} else {
		l.Covered = text
	}
	if text == nil && l.OK() {
		text = []byte{}
	}
	return reading{l.Status, text}
}

// quotedPrintable decodes data as quoted-printable, or returns nil.
func quotedPrintable(data []byte) []byte {
	if !bytes.ContainsRune(data, '=') {
		return nil
	}
	m, err := eml.Parse(append([]byte("Content-Transfer-Encoding: quoted-printable\r\n\r\n"), data...))
	if err != nil {
		return nil
	}
	out, _, err := readLimited(m.Root.Content(), 1<<62)
	if err != nil {
		return nil
	}
	return out
}
