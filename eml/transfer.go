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
	defects []item.Defect
}

// NewDecoder returns a Decoder of r.
func NewDecoder(r io.Reader, e TransferEncoding) *Decoder { return &Decoder{} }

// Read implements io.Reader.
func (d *Decoder) Read(p []byte) (int, error) { return 0, errNotImplemented }

// Defects returns the repairs made in what has been read so far, one for each
// kind, with the offset in the encoded input where it first happened.
func (d *Decoder) Defects() []item.Defect { return d.defects }

// NewEncoder returns a writer that applies a transfer encoding to what is
// written to it. Close must be called to write the end; it does not close w.
// Line breaks in text written through quoted-printable are written as CRLF.
func NewEncoder(w io.Writer, e TransferEncoding) io.WriteCloser { return nil }
