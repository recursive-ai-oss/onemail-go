package imap

import "recursiveai.org/go/onemail/item"

// budget bounds what is kept of a server's responses: each is within the
// limits on its own, but there is no end to how many there can be.
type budget struct {
	count int
	bytes int64
	lim   Limits
	spent bool
}

func (c *Conn) budget() *budget { return &budget{lim: c.cfg.limits} }

// take reports whether r may be kept, and remembers a refusal.
func (b *budget) take(r *Response) bool {
	if b.spent || b.count >= b.lim.MaxItems || r.size > b.lim.MaxResponse-b.bytes {
		b.spent = true
		return false
	}
	b.count++
	b.bytes += r.size
	return true
}

func (b *budget) err() error {
	if !b.spent {
		return nil
	}
	return &item.LimitError{Limit: "responses of one command", Max: b.lim.MaxResponse}
}
