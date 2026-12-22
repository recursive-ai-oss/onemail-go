package eml

import (
	"io"

	"recursiveai.org/go/onemail/item"
)

// Message is a parsed or built message: its entity tree, and the view of it as
// an [item.Item]. The view is read from the tree on each call, so it shows
// edits. A Message is not safe for concurrent use.
//
// The item view chooses bodies as follows. In multipart/alternative the last
// matching child wins (RFC 2046 section 5.1.4); multipart/related and
// multipart/signed are searched in their first child only; any other multipart
// gives the first match in order; message parts are not searched; a part
// marked "attachment" is never a body. Attachments are every other leaf and
// message part in document order, except another rendering of the body directly
// inside a multipart/alternative.
//
// Defects offsets are relative to the first byte of this message, which for an
// embedded message is not the first byte of the outer input.
type Message struct {
	// Root is the message's outermost entity.
	Root *Entity
}

var _ item.Item = (*Message)(nil)

// Parse reads a message held in memory. The Message refers to data rather than
// copying it, so data must not be modified while the Message is in use.
//
// Malformed input is not an error: it is read as well as it can be and
// reported by [Message.Defects].
func Parse(data []byte, opts ...Option) (*Message, error) {
	return nil, errNotImplemented
}

// ParseReaderAt reads a message of size bytes from r, such as an open file.
// Header blocks are read into memory; bodies stay in r and are read when asked
// for, so memory does not grow with their size. r must stay open and unchanged
// while the Message is in use. Only errors from r are returned.
func ParseReaderAt(r io.ReaderAt, size int64, opts ...Option) (*Message, error) {
	return nil, errNotImplemented
}

// NewMessage returns a message with root as its outermost entity.
func NewMessage(root *Entity) *Message { return &Message{Root: root} }

// WriteTo writes the message. A message that has not been changed is written
// byte for byte as it was read. A truncated message is written only as far as
// it was read. It implements io.WriterTo.
func (m *Message) WriteTo(w io.Writer) (int64, error) { return 0, errNotImplemented }

// Truncated reports that input beyond Limits.MaxTotalBytes was not read.
func (m *Message) Truncated() bool { return false }

// Kind returns [item.KindMessage].
func (m *Message) Kind() item.Kind { return item.KindMessage }

// Subject returns the decoded Subject field.
func (m *Message) Subject() (string, bool) { return "", false }

// From returns the mailboxes of the From field.
func (m *Message) From() []item.Address { return nil }

// Sender returns the mailbox of the Sender field.
func (m *Message) Sender() (item.Address, bool) { return item.Address{}, false }

// To returns the mailboxes of the To field.
func (m *Message) To() []item.Address { return nil }

// Cc returns the mailboxes of the Cc field.
func (m *Message) Cc() []item.Address { return nil }

// Bcc returns the mailboxes of the Bcc field.
func (m *Message) Bcc() []item.Address { return nil }

// ReplyTo returns the mailboxes of the Reply-To field.
func (m *Message) ReplyTo() []item.Address { return nil }

// Sent returns the date of the Date field.
func (m *Message) Sent() (item.Date, bool) { return item.Date{}, false }

// Date returns the Date field for [item.DateHeader], and otherwise what
// [WithDate] recorded.
func (m *Message) Date(source item.DateSource) (item.Date, bool) { return item.Date{}, false }

// MessageID returns the identifier in the Message-ID field.
func (m *Message) MessageID() string { return "" }

// InReplyTo returns the identifiers in the In-Reply-To field.
func (m *Message) InReplyTo() []string { return nil }

// References returns the identifiers in the References field.
func (m *Message) References() []string { return nil }

// ConversationTopic returns the decoded Thread-Topic field.
func (m *Message) ConversationTopic() (string, bool) { return "", false }

// ConversationIndex returns the decoded Thread-Index field.
func (m *Message) ConversationIndex() []byte { return nil }

// TextBody returns the text/plain body, or nil.
func (m *Message) TextBody() (*item.Body, error) { return nil, errNotImplemented }

// HTMLBody returns the text/html body, or nil.
func (m *Message) HTMLBody() (*item.Body, error) { return nil, errNotImplemented }

// RTFBody returns nil: MIME messages carry no rich text body of their own.
func (m *Message) RTFBody() (*item.Body, error) { return nil, nil }

// Attachments returns the attachments. An attached message has an Embedded
// item, which is a *Message.
func (m *Message) Attachments() ([]item.Attachment, error) { return nil, errNotImplemented }

// Defects returns the defects of the whole tree and of the header fields the
// view reads.
func (m *Message) Defects() []item.Defect { return nil }

// Provenance returns where the message came from; see [WithProvenance].
func (m *Message) Provenance() item.Provenance { return item.Provenance{} }
