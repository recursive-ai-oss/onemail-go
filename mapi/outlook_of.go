package mapi

import "recursiveai.org/go/onemail/item"

// Outlook returns the message itself. A type that embeds a Message, such as
// pst.Message, inherits the method, which is how [Of] finds the Outlook
// message under any item.
func (m *Message) Outlook() *Message { return m }

// Of returns the Outlook message under an item: the item itself when it is a
// Message, or the Message inside a type that wraps one, such as a message of a
// PST or OST store. ok is false for every other item, such as a MIME message.
//
// Use it instead of a type assertion to *Message, which does not see wrappers.
func Of(it item.Item) (m *Message, ok bool) {
	if w, is := it.(interface{ Outlook() *Message }); is {
		m = w.Outlook()
	}
	return m, m != nil
}
