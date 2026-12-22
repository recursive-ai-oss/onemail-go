package pst

import (
	"context"
	"io"
	"iter"

	"recursiveai.org/go/onemail/mapi"
)

// Counts is what [Store.Check] read.
type Counts struct {
	// Folders includes the root and search folders.
	Folders int
	// Messages are the messages the folders list, associated ones included,
	// and not those embedded in other messages.
	Messages int
	// Recipients, Attachments and Properties are those of all messages,
	// embedded ones included; Properties counts those of messages, recipients
	// and attachments.
	Recipients, Attachments, Properties int
	EmbeddedMessages                    int
}

// Check reads everything in the store, one message at a time: every folder,
// message, recipient, attachment with its data and embedded message. It is a
// way to validate a file in one call: what was found wrong is then in
// [Store.Defects] and on the objects, and the counts say what was there to
// read. The error is that of ctx, or of reading the file or an attachment's
// data, and the counts are then those reached.
func (s *Store) Check(ctx context.Context) (Counts, error) {
	var c Counts
	var stack []*mapi.Message
	for _, f := range s.folders {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		c.Folders++
		for _, list := range []iter.Seq2[*Message, error]{f.Messages(), f.Associated()} {
			for top, err := range list {
				if err != nil {
					return c, err
				}
				c.Messages++
				stack = append(stack[:0], top.Message)
				for len(stack) > 0 {
					if err := ctx.Err(); err != nil {
						return c, err
					}
					m := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					if err := c.message(ctx, m, &stack); err != nil {
						return c, err
					}
				}
			}
		}
	}
	return c, ctx.Err()
}

// message counts one message and adds those embedded in it to the stack.
func (c *Counts) message(ctx context.Context, m *mapi.Message, stack *[]*mapi.Message) error {
	c.Properties += m.Props.Len()
	recipients, err := m.RecipientTable()
	if err != nil {
		return err
	}
	c.Recipients += len(recipients)
	for _, r := range recipients {
		c.Properties += r.Props.Len()
	}
	attachments, err := m.AttachmentTable()
	if err != nil {
		return err
	}
	c.Attachments += len(attachments)
	for _, a := range attachments {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.Properties += a.Props.Len()
		if data := a.Data(); data != nil {
			r, err := data.Open()
			if err != nil {
				return err
			}
			_, err = io.Copy(io.Discard, r)
			r.Close()
			if err != nil {
				return err
			}
		}
		inner, err := a.Message()
		if err != nil {
			return err
		}
		if inner != nil {
			c.EmbeddedMessages++
			*stack = append(*stack, inner)
		}
	}
	return nil
}
