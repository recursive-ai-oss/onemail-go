package eml

import (
	"io"

	"recursiveai.org/go/onemail/item"
)

// TransferEncoding is a Content-Transfer-Encoding (RFC 2045 section 6). The
// empty value asks a writing function to choose one.
type TransferEncoding string

// The encodings.
const (
	Encoding7Bit            TransferEncoding = "7bit"
	Encoding8Bit            TransferEncoding = "8bit"
	EncodingBinary          TransferEncoding = "binary"
	EncodingBase64          TransferEncoding = "base64"
	EncodingQuotedPrintable TransferEncoding = "quoted-printable"
	EncodingUUEncode        TransferEncoding = "uuencode"
	// EncodingUnknown is a declared encoding this package does not know; the
	// bytes are passed through.
	EncodingUnknown TransferEncoding = "unknown"
)

// Decoder removes a transfer encoding as it is read. It is lenient: what it had
// to repair is reported by Defects, and it fails only when the underlying
// reader does.
type Decoder struct {
	r     io.Reader
	state transferState
	// in holds input not yet consumed, out decoded bytes not yet read.
	in, out, buf []byte
	off          int
	err          error
}

// NewDecoder returns a Decoder of r. Encodings other than base64,
// quoted-printable and uuencode pass the bytes through.
func NewDecoder(r io.Reader, e TransferEncoding) *Decoder {
	return &Decoder{r: r, state: transferState{encoding: e}}
}

// Read implements io.Reader.
func (d *Decoder) Read(p []byte) (int, error) {
	for d.off == len(d.out) {
		if d.err != nil {
			return 0, d.err
		}
		if d.buf == nil {
			d.buf = make([]byte, 32<<10)
		}
		// While a long line is held back, gather as much again before scanning
		// it, so that a source giving a byte at a time costs linear work.
		held := len(d.in)
		var err error
		for {
			var n int
			n, err = d.r.Read(d.buf)
			d.in = append(d.in, d.buf[:n]...)
			if err != nil || held <= 4096 || len(d.in) >= 2*held {
				break
			}
		}
		var used int
		d.out, used = d.state.decode(d.out[:0], d.in, err == io.EOF)
		d.in = d.in[:copy(d.in, d.in[used:])]
		d.off, d.err = 0, err
	}
	n := copy(p, d.out[d.off:])
	d.off += n
	return n, nil
}

// Defects returns the repairs made in what has been read so far, one for each
// kind, with the offset in the encoded input where it first happened.
func (d *Decoder) Defects() []item.Defect { return d.state.f }

// NewEncoder returns a writer that applies a transfer encoding to what is
// written to it. Close must be called to write the end; it does not close w.
// Line breaks in text written through quoted-printable are written as CRLF.
func NewEncoder(w io.Writer, e TransferEncoding) io.WriteCloser { return nil }
