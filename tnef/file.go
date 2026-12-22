package tnef

import (
	"io"
	"os"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// File is a stream read as a message.
//
// Attributes that stand for properties (subject, dates, sender, and so on)
// become those properties as MS-OXTNEF section 2.1.3.3 says; where the stream
// also encapsulates the property itself, that one is used. Text attributes
// become 8-bit string properties holding the bytes as stored, in the code page
// of attOemCodepage. An embedded message is reached through
// [mapi.Attachment.Message]; its bytes are then not kept as a property.
type File struct {
	doc      *Document
	message  *mapi.Message
	codePage int
	defects  defects
	offsets  map[*mapi.Attachment]int64
	closer   io.Closer
}

// Parse reads the message in data, which is retained and must not be modified
// while the message is in use. It returns [ErrFormat] when data is not TNEF. Of
// the options it takes [WithLimits], [WithCodePage] and [WithoutChecksums].
func Parse(data []byte, opts ...Option) (*File, error) {
	cfg := newConfig(opts)
	return read(source{mem: data}, int64(len(data)), &cfg)
}

// NewFile is [Parse] over size bytes of r. Attachment data and long values are
// read from r when asked for.
func NewFile(r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	cfg := newConfig(opts)
	return read(source{r: r}, size, &cfg)
}

// Open is [NewFile] on the named file. Close the File when done with it.
func Open(name string, opts ...Option) (*File, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	out, err := NewFile(f, info.Size(), opts...)
	if err != nil {
		f.Close()
		return nil, err
	}
	out.closer = f
	return out, nil
}

// Close closes the file [Open] opened. It does nothing otherwise.
func (f *File) Close() error {
	if f.closer == nil {
		return nil
	}
	return f.closer.Close()
}

// Message returns the message. Its Defects method also reports what was wrong
// with the stream.
func (f *File) Message() *mapi.Message { return f.message }

// Document returns the attribute layer of the outer stream.
func (f *File) Document() *Document { return f.doc }

// CodePage returns attOemCodepage of the outer stream, or 0 when it has none.
func (f *File) CodePage() int { return f.codePage }

// Defects returns what was found wrong with the stream and the streams
// embedded in it.
func (f *File) Defects() []item.Defect { return f.defects.all() }

// DroppedDefects is the number of defects beyond Limits.MaxDefects.
func (f *File) DroppedDefects() int { return f.defects.dropped }

// AttachmentOffset returns the position in the input of the first attribute of
// an attachment read from it.
func (f *File) AttachmentOffset(a *mapi.Attachment) (int64, bool) {
	off, ok := f.offsets[a]
	return off, ok
}
