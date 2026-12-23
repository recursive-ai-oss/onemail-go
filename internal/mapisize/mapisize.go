// Package mapisize measures what a message costs to write again.
package mapisize

import "recursiveai.org/go/onemail/mapi"

// Of returns the bytes of the values of m, of its recipients and of its
// attachments. The messages attached to it are not included. A value or a
// table that cannot be read counts for nothing.
func Of(m *mapi.Message) int64 {
	n := of(&m.Object)
	recipients, _ := m.RecipientTable()
	for _, r := range recipients {
		n += of(&r.Object)
	}
	attachments, _ := m.AttachmentTable()
	for _, a := range attachments {
		n += of(&a.Object)
	}
	return n
}

func of(o *mapi.Object) int64 {
	n := int64(64)
	for p := range o.Props.All() {
		for i := range p.Count() {
			size, _ := p.ValueSize(i)
			n += size
		}
	}
	return n
}
