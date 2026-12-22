// Package item is the read view shared by everything OneMail reads: a MIME
// message, an Outlook message, a stored appointment or contact all answer the
// same questions through [Item].
//
// The view is for code that reads mail. Code that needs every byte, or the
// properties only one format has, type-asserts to that format's own type, such
// as *eml.Message.
//
// Reading never fails on damaged content: what had to be repaired, guessed or
// left out is reported by [Item.Defects]. Errors are kept for reading the bytes
// themselves (an I/O failure, a closed store) and for limits that cannot be
// met by leaving something out.
package item

// Item is one message, appointment, contact, task or other stored object.
//
// The method set is final: what is learnt about items later is offered through
// optional interfaces, so a type of yours that implements Item keeps doing so.
//
// Text accessors return decoded text and never fail: a value that is damaged is
// repaired as far as possible and reported by Defects. Values are read when
// asked for, so an Item that reads from a file or a store is usable only while
// that source is open. An Item is not safe for concurrent use unless the type
// that implements it says so. Callers must not modify returned slices.
type Item interface {
	// Kind says what sort of object this is.
	Kind() Kind

	// Subject returns the subject, or a calendar entry's summary or a
	// contact's display name. ok is false when the item states none, which
	// differs from stating an empty one.
	Subject() (subject string, ok bool)

	// From returns the authors. Groups are replaced by their members.
	From() []Address
	// Sender returns who sent the item when that is stated separately from
	// the author.
	Sender() (a Address, ok bool)
	// To returns the primary recipients, groups replaced by their members.
	To() []Address
	// Cc returns the copy recipients.
	Cc() []Address
	// Bcc returns the blind copy recipients, where the item records them.
	Bcc() []Address
	// ReplyTo returns where replies are asked to go.
	ReplyTo() []Address

	// Sent returns the item's own date. ok is false when it has none or it
	// cannot be read.
	Sent() (d Date, ok bool)
	// Date returns the date recorded by one source.
	Date(source DateSource) (d Date, ok bool)

	// MessageID returns the message identifier without angle brackets, or "".
	MessageID() string
	// InReplyTo returns the identifiers of the messages answered, without
	// angle brackets.
	InReplyTo() []string
	// References returns the identifiers of the thread, oldest first, without
	// angle brackets.
	References() []string
	// ConversationTopic returns the Outlook conversation topic, or the
	// Thread-Topic header.
	ConversationTopic() (topic string, ok bool)
	// ConversationIndex returns the Outlook conversation index, or the decoded
	// Thread-Index header; nil when there is none.
	ConversationIndex() []byte

	// TextBody returns the stored plain text body, or nil and no error when
	// there is none. It is a stored candidate, not a conversion of another
	// body.
	TextBody() (*Body, error)
	// HTMLBody returns the stored HTML body, or nil when there is none. It is
	// not sanitised.
	HTMLBody() (*Body, error)
	// RTFBody returns the stored rich text body, decompressed, or nil when
	// there is none.
	RTFBody() (*Body, error)

	// Attachments returns everything attached to the item, in the item's own
	// order. Bodies are not attachments.
	Attachments() ([]Attachment, error)

	// Defects returns what was repaired, guessed or refused while reading the
	// item. The result is the same whichever other methods were called before.
	// Repairs found while decoding content are reported by the format's own
	// API, because finding them means decoding everything.
	Defects() []Defect

	// Provenance says where the item was read from.
	Provenance() Provenance
}

// Kind is the sort of object an [Item] is.
type Kind uint8

// The kinds. The zero value is KindOther.
const (
	KindOther Kind = iota
	KindMessage
	KindAppointment
	KindContact
	KindTask
	KindNote
	KindJournal
	KindDistributionList
)

var kindNames = [...]string{"other", "message", "appointment", "contact", "task", "note", "journal", "distribution-list"}

// String returns the lower-case name of the kind, such as "distribution-list".
// An unknown value is "other".
func (k Kind) String() string {
	if int(k) >= len(kindNames) {
		return kindNames[0]
	}
	return kindNames[k]
}

// Address is one mailbox.
type Address struct {
	// Name is the decoded display name, "" when there is none.
	Name string
	// Addr is the address without angle brackets, comments or folding, with
	// any quoting of the local part kept. It is what was written, which may
	// not be a valid address. An Outlook item whose SMTP address cannot be
	// found holds its stored address here.
	Addr string
	// X500 is the Exchange distinguished name of an Outlook address, else "".
	X500 string
}
