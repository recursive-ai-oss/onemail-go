package item

import (
	"bytes"
	"io"
	"os"

	"recursiveai.org/go/onemail/internal/inmem"
)

// Content is a run of bytes that is read when wanted: a body, an attachment,
// or what a caller attaches to a new message. It lets large data stay in its
// file or store.
type Content interface {
	// Open returns a reader of the bytes from the start. It may be called any
	// number of times. Errors reading the source, and limits on expanding it,
	// are returned here or by the reader.
	Open() (io.ReadCloser, error)
	// Size returns the number of bytes Open's reader yields. Where the source
	// does not record it, finding it means reading the content once.
	Size() (int64, error)
}

// Bytes returns Content over b, which is retained and must not be modified
// while the Content is in use.
func Bytes(b []byte) Content { return inmem.Content(b) }

// File returns Content read from the named file each time it is opened. The
// file is not touched until then, so a missing file is reported by Open or
// Size.
func File(name string) Content { return fileContent(name) }

type fileContent string

func (f fileContent) Open() (io.ReadCloser, error) { return os.Open(string(f)) }

func (f fileContent) Size() (int64, error) {
	info, err := os.Stat(string(f))
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// Body is one stored body of an item.
type Body struct {
	// ContentType is the media type in lower case, such as "text/html".
	ContentType string
	// Charset is the charset as the item states it, or "".
	Charset string
	// Content is the stored bytes with any transfer encoding or compression
	// removed, still in their charset.
	Content Content
	// Decode turns the stored bytes into text by the rules of the format they
	// came from, including what to do with a missing or unknown charset. When
	// nil the bytes are taken as UTF-8.
	Decode func([]byte) string
}

// Text reads the body and decodes it. Line endings are left as stored. The
// whole body is held in memory; use Content to stream a large one.
func (b *Body) Text() (string, error) {
	if t, ok := b.Content.(inmem.Text); ok && b.Decode == nil {
		return string(t), nil
	}
	data, ok := b.Content.(inmem.Content)
	if !ok {
		var err error
		if data, err = readContent(b.Content); err != nil {
			return "", err
		}
	}
	if b.Decode == nil {
		return string(data), nil
	}
	return b.Decode(data), nil
}

// Incomplete reports whether c is known to hold less than what it stands for,
// part of it having been lost to damage, as with a truncated stream or missing
// blocks of a store, or left out by a limit. A Content says so by having a method Incomplete() bool; one
// without that method is taken to be whole. Bytes that are all there but wrong,
// as a failed checksum shows, are not incomplete.
func Incomplete(c Content) bool {
	cut, ok := c.(interface{ Incomplete() bool })
	return ok && cut.Incomplete()
}

// Attachment is one thing attached to an item. It is either bytes (Content), or
// another item (Embedded), or both when the embedded item also has a byte form,
// as a message attached to a MIME message does.
type Attachment struct {
	// FileName is the decoded file name as the item gives it, or "". It is
	// untrusted: it may hold path separators, control characters or a reserved
	// device name, so do not use it as a path as it is.
	FileName string
	// ContentType is the media type in lower case.
	ContentType string
	// ContentTypeInferred reports that the item stored no specific type and
	// ContentType was chosen from the file name's extension.
	ContentTypeInferred bool
	// ContentID is the identifier a "cid:" reference uses, without angle
	// brackets, or "".
	ContentID string
	// ContentLocation is the other name HTML can use for the attachment
	// (RFC 2557), or "".
	ContentLocation string
	// Inline reports that the attachment is meant to be shown within a body.
	Inline bool
	// Content is the attached bytes, decoded; nil for an embedded item that
	// has no byte form.
	Content Content
	// Missing reports that the source names the attachment but does not hold
	// its bytes, as an archive without the file does. Content then reads as
	// empty.
	Missing bool
	// Embedded opens the attached item; nil when the attachment is not an item.
	Embedded func() (Item, error)
}

// expected bounds the room made for content on the word of its reader.
const expected = 4 << 20

// readContent reads all of c, into one buffer when its reader tells the length.
func readContent(c Content) ([]byte, error) {
	r, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	// A reader that holds all of it, for itself alone, hands it over.
	if d, ok := r.(interface{ DecodedBytes() []byte }); ok {
		return d.DecodedBytes(), nil
	}
	s, ok := r.(interface{ Size() int64 })
	if !ok {
		return io.ReadAll(r)
	}
	var b bytes.Buffer
	b.Grow(int(max(0, min(s.Size(), expected))) + bytes.MinRead)
	_, err = b.ReadFrom(r)
	return b.Bytes(), err
}
