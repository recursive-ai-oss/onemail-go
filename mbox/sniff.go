package mbox

import (
	"bytes"
	"io"
)

// Sniff reports whether head, the start of a file, begins as an mbox does:
// after any empty lines, an envelope line. A few kilobytes are enough.
func Detect(head []byte) bool {
	for {
		switch {
		case bytes.HasPrefix(head, []byte("\n")):
			head = head[1:]
		case bytes.HasPrefix(head, []byte("\r\n")):
			head = head[2:]
		default:
			if !bytes.HasPrefix(head, from) {
				return false
			}
			if i := bytes.IndexByte(head, '\n'); i >= 0 {
				head = head[:i+1]
			}
			return isEnvelope(head)
		}
	}
}

// Evidence says what decided the variant [DetectVariant] found.
type Evidence uint8

// The evidence, from none to the variant each points to.
const (
	EvidenceNone Evidence = iota
	// A valid Content-Length and quoted lines: mboxcl.
	EvidenceLengthWithQuoting
	// A valid Content-Length around an unquoted envelope line: mboxcl2.
	EvidenceLengthWithEnvelope
	// A valid Content-Length and neither: mboxcl.
	EvidenceLengthOnly
	// A line quoted more than once: mboxrd.
	EvidenceMultiplyQuoted
	// A line quoted once, taken as mboxrd.
	EvidenceSinglyQuoted
)

var evidenceNames = [...]string{"none", "content-length-with-quoting", "content-length-with-unquoted-envelope",
	"content-length-only", "multiply-quoted-from", "single-quoted-from"}

// String returns the name, such as "content-length-only".
func (e Evidence) String() string {
	if int(e) >= len(evidenceNames) {
		e = EvidenceNone
	}
	return evidenceNames[e]
}

// Detection is what [DetectVariant] concludes.
type Detection struct {
	// IsMbox is what [Detect] says of the start of the file.
	IsMbox bool
	// Variant is VariantUnknown without evidence, which reads any file.
	Variant  Variant
	Evidence Evidence
	// Messages is the number of messages examined.
	Messages int
}

// sniffBytes is how much of a file Detect gives to Sniff, beyond leading empty
// lines.
const sniffBytes = 8 << 10

// Detect guesses the variant of a file from its first messages, within
// Limits.MaxDetectBytes and MaxDetectMessages. Reading never depends on calling
// it. The only errors are those of r.
func DetectVariant(r io.ReaderAt, size int64, opts ...Option) (Detection, error) {
	f := NewFile(r, size, append(opts[:len(opts):len(opts)], WithVariant(VariantUnknown))...)
	var d Detection
	p := parser{f: f, w: f.window(), limit: min(f.size, f.c.limits.MaxDetectBytes)}
	e, err := p.nextEnvelope(0, nil)
	if err != nil || e.at >= p.limit {
		return d, err
	}
	// Only empty lines may precede the first envelope line.
	for at := int64(0); at < e.at; {
		line, err := p.w.bytes(at, int(min(e.at-at, 2)))
		if err != nil {
			return d, err
		}
		switch {
		case line[0] == '\n':
			at++
		case string(line) == "\r\n":
			at += 2
		default:
			return d, nil
		}
	}
	head, err := p.w.bytes(e.at, sniffBytes)
	if err != nil || !Detect(head) {
		return d, err
	}
	d.IsMbox = true

	var length, envelope, single, multiple bool
	for e.at < p.limit && d.Messages < f.c.limits.MaxDetectMessages {
		m, next, err := p.record(e)
		if err != nil {
			return d, err
		}
		d.Messages++
		valid := m.ContentLength >= 0
		length = length || valid
		end := min(m.MessageOffset+m.MessageLength, p.limit)
		for at := m.MessageOffset; at < end; {
			nextLine, long, err := p.w.lineEnd(at, f.c.limits.MaxEnvelopeLineBytes, true)
			if err != nil {
				return d, err
			}
			line, err := p.w.bytes(at, int(min(nextLine-at, int64(f.c.limits.MaxEnvelopeLineBytes)+2)))
			if err != nil {
				return d, err
			}
			quotes := len(line) - len(bytes.TrimLeft(line, ">"))
			if bytes.HasPrefix(line[quotes:], from) {
				switch {
				case quotes > 1:
					multiple = true
				case quotes == 1:
					single = true
				case valid && !long && isEnvelope(line):
					envelope = true
				}
			}
			at = nextLine
		}
		e = next
	}
	switch {
	case envelope:
		d.Variant, d.Evidence = VariantMboxcl2, EvidenceLengthWithEnvelope
	case length && (single || multiple):
		d.Variant, d.Evidence = VariantMboxcl, EvidenceLengthWithQuoting
	case length:
		d.Variant, d.Evidence = VariantMboxcl, EvidenceLengthOnly
	case multiple:
		d.Variant, d.Evidence = VariantMboxrd, EvidenceMultiplyQuoted
	case single:
		d.Variant, d.Evidence = VariantMboxrd, EvidenceSinglyQuoted
	}
	return d, nil
}
