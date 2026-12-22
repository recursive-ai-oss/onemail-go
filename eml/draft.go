package eml

import (
	"time"

	"recursiveai.org/go/onemail/item"
)

// Draft describes a new message. Fill in what it needs and call Message.
type Draft struct {
	From []Address
	// Sender is set when someone other than the author sends.
	Sender               *Address
	ReplyTo, To, Cc, Bcc []Address
	Subject              string
	Date                 time.Time // the current time when zero
	// MessageID is the identifier without angle brackets. When
	// empty, a random one is made with the domain of the first From address,
	// or "localhost" when that has none: mail without an identifier is often
	// taken for spam. To send none, delete the field from the built message.
	MessageID             string
	InReplyTo, References []string

	// Text and HTML are the body. With both, they are written as
	// multipart/alternative.
	Text, HTML string
	// Attachments are added in order. Inline ones are grouped with the HTML
	// body in a multipart/related.
	Attachments []Attachment
	// Header holds further fields, written after those above.
	Header Header
	// Boundary supplies multipart boundaries, as [WithBoundaries] does; nil
	// for random ones.
	Boundary func() string
}

// Attachment is a file to attach to a [Draft].
type Attachment struct {
	// Name is the file name shown to the recipient.
	Name string
	// ContentType is the media type; application/octet-stream when empty.
	ContentType string
	// ContentID lets the HTML body refer to the attachment as "cid:...".
	ContentID string
	// Inline marks an attachment shown within the body.
	Inline bool
	// Content is read when the message is written; see [item.Bytes] and
	// [item.File].
	Content item.Content
}

// Message builds the message. Its output is reproducible when Date, MessageID
// and Boundary are all set. It reads no attachment content; that happens when
// the message is written.
//
// A Bcc list is written to the header as a mail client's draft has it. Code
// that sends the message must remove the field first.
func (d *Draft) Message() (*Message, error) { return nil, errNotImplemented }
