package imap

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"time"
)

// StoreMode says what Store does with the flags.
type StoreMode uint8

const (
	// SetFlags replaces the message's flags.
	SetFlags StoreMode = iota
	// AddFlags adds to them.
	AddFlags
	// RemoveFlags takes from them.
	RemoveFlags
)

type storeConfig struct {
	loud           bool
	unchangedSince *uint64
}

// StoreOption changes how flags are stored.
type StoreOption func(*storeConfig)

// Loud leaves .SILENT off, so the server reports the new flags as events.
func Loud() StoreOption { return func(c *storeConfig) { c.loud = true } }

// UnchangedSince stores only on messages not changed after modSeq (RFC 7162);
// it needs CONDSTORE.
func UnchangedSince(modSeq uint64) StoreOption {
	return func(c *storeConfig) { c.unchangedSince = &modSeq }
}

// Store changes the flags of the messages of set. With UnchangedSince it
// returns the messages the server refused, as numbers of the kind set holds.
func (c *Client) Store(ctx context.Context, set SeqSet, mode StoreMode, flags []string, opts ...StoreOption) (SeqSet, error) {
	var s storeConfig
	for _, o := range opts {
		o(&s)
	}
	none := SeqSet{uid: set.uid}
	cmd := verbFor("STORE", set.uid).Set(set)
	if s.unchangedSince != nil {
		if !c.c.HasCapability("QRESYNC") {
			if err := c.need("CONDSTORE"); err != nil {
				return none, err
			}
		}
		cmd.Open().Atom("UNCHANGEDSINCE").Number(*s.unchangedSince).Close()
	}
	item := "FLAGS"
	switch mode {
	case AddFlags:
		item = "+FLAGS"
	case RemoveFlags:
		item = "-FLAGS"
	}
	if !s.loud {
		item += ".SILENT"
	}
	cmd.Atom(item).Flags(flags...)
	var modified SeqSet
	note := func(r *Response) {
		if r != nil && r.Code.is("MODIFIED") && len(r.Code.Args) == 1 {
			if m, err := ParseSeqSet(r.Code.Args[0].Text()); err == nil {
				modified = m
			}
		}
	}
	res, err := c.run(ctx, cmd, note)
	note(res)
	modified.uid = set.uid
	return modified, err
}

// CopyResult is where copied or moved messages went (COPYUID, RFC 4315).
type CopyResult struct {
	// UIDValidity of the destination, or 0 when the server does not say.
	UIDValidity uint32
	// Source and Destination correspond by position.
	Source, Destination []uint32
}

// ordered expands a set in the order written, which COPYUID's two sets
// correspond by.
func ordered(s SeqSet, limit int) []uint32 {
	var out []uint32
	for _, r := range s.ranges {
		if r.first == 0 || r.last == 0 {
			continue
		}
		lo, hi := min(r.first, r.last), max(r.first, r.last)
		for n := uint64(lo); n <= uint64(hi) && len(out) < limit; n++ {
			out = append(out, uint32(n))
		}
	}
	return out
}

func (c *Client) noteCopy(res *CopyResult, r *Response) {
	if r == nil || !r.Code.is("COPYUID") || len(r.Code.Args) != 3 {
		return
	}
	validity, ok := number32(r.Code.Args[0])
	from, err1 := ParseSeqSet(r.Code.Args[1].Text())
	to, err2 := ParseSeqSet(r.Code.Args[2].Text())
	if ok && err1 == nil && err2 == nil {
		n := c.c.cfg.limits.MaxItems
		*res = CopyResult{validity, ordered(from, n), ordered(to, n)}
	}
}

func (c *Client) transfer(ctx context.Context, verb string, set SeqSet, mailbox string) (*CopyResult, error) {
	res := &CopyResult{Source: []uint32{}, Destination: []uint32{}}
	done, err := c.run(ctx, verbFor(verb, set.uid).Set(set).Mailbox(mailbox), func(r *Response) { c.noteCopy(res, r) })
	if err != nil {
		return nil, err
	}
	c.noteCopy(res, done)
	return res, nil
}

// Copy copies messages to another mailbox.
func (c *Client) Copy(ctx context.Context, set SeqSet, mailbox string) (*CopyResult, error) {
	return c.transfer(ctx, "COPY", set, mailbox)
}

// Move moves messages to another mailbox, with MOVE (RFC 6851). Without it, and
// only for UIDs on a server with UIDPLUS, it copies, marks the originals
// deleted and expunges exactly those. No other message can be expunged.
func (c *Client) Move(ctx context.Context, set SeqSet, mailbox string) (*CopyResult, error) {
	if c.c.HasCapability("MOVE") {
		return c.transfer(ctx, "MOVE", set, mailbox)
	}
	if !set.uid || !c.c.HasCapability("UIDPLUS") {
		return nil, &CapabilityError{"MOVE"}
	}
	res, err := c.Copy(ctx, set, mailbox)
	if err != nil {
		return nil, err
	}
	if _, err := c.Store(ctx, set, AddFlags, []string{`\Deleted`}); err != nil {
		return nil, err
	}
	_, err = c.ExpungeUIDs(ctx, set)
	return res, err
}

func (c *Client) expunge(ctx context.Context, cmd *Command) ([]Event, error) {
	if c.busy {
		return nil, ErrBusy
	}
	events := []Event{}
	var all []Event
	c.capture = &all
	defer func() { c.capture = nil }()
	_, err := c.run(ctx, cmd, nil)
	for _, e := range all {
		if e.Kind == EventExpunge || e.Kind == EventVanished {
			events = append(events, e)
		}
	}
	return events, err
}

// Expunge removes every message marked deleted and returns what the server
// reported gone.
func (c *Client) Expunge(ctx context.Context) ([]Event, error) {
	return c.expunge(ctx, NewCommand("EXPUNGE"))
}

// ExpungeUIDs removes those of the given messages that are marked deleted (UID
// EXPUNGE, RFC 4315).
func (c *Client) ExpungeUIDs(ctx context.Context, uids SeqSet) ([]Event, error) {
	if err := c.need("UIDPLUS"); err != nil {
		return nil, err
	}
	return c.expunge(ctx, NewCommand("UID EXPUNGE").Set(uids))
}

// AppendMessage is a message to upload.
type AppendMessage struct {
	// Data is the message. When Reader is set it is used instead, and yields
	// Size bytes, which are sent as they are read.
	Data   []byte
	Reader io.Reader
	Size   int64
	Flags  []string
	// Date is the internal date; zero leaves it to the server.
	Date time.Time
}

// AppendResult is where appended messages went (APPENDUID, RFC 4315).
type AppendResult struct {
	// UIDValidity is 0 when the server does not say.
	UIDValidity uint32
	UIDs        []uint32
}

// Append uploads messages: in one command with MULTIAPPEND (RFC 3502), else
// one by one. A message larger than the server's APPENDLIMIT, or one holding
// NUL on a server without BINARY, is refused before anything is sent. A NUL in
// a message from a reader is only met as it is sent: the upload then fails and
// the connection is closed, so that the server keeps nothing. With BINARY a
// message holding NUL is sent unaltered (RFC 3516 section 4.4).
func (c *Client) Append(ctx context.Context, mailbox string, messages ...AppendMessage) (*AppendResult, error) {
	if c.busy {
		return nil, ErrBusy
	}
	if len(messages) == 0 {
		return nil, argumentError("no message")
	}
	limit, limited := c.AppendLimit()
	for _, m := range messages {
		size := m.Size
		if m.Reader == nil {
			size = int64(len(m.Data))
			if bytes.IndexByte(m.Data, 0) >= 0 && !c.c.HasCapability("BINARY") {
				return nil, argumentError("message holds NUL")
			}
		}
		if limited && size >= 0 && uint64(size) > limit {
			return nil, argumentError("message is larger than the server accepts")
		}
		if err := NewCommand("APPEND").Flags(m.Flags...).Err(); err != nil {
			return nil, err
		}
	}
	res := &AppendResult{UIDs: []uint32{}}
	batch := 1
	if c.c.HasCapability("MULTIAPPEND") {
		batch = len(messages)
	}
	for i := 0; i < len(messages); i += batch {
		cmd := NewCommand("APPEND").Mailbox(mailbox)
		for _, m := range messages[i : i+batch] {
			c.appendOne(cmd, m)
		}
		note := func(r *Response) {
			if r == nil || !r.Code.is("APPENDUID") || len(r.Code.Args) != 2 {
				return
			}
			validity, ok := number32(r.Code.Args[0])
			uids, err := ParseSeqSet(r.Code.Args[1].Text())
			if ok && err == nil {
				res.UIDValidity = validity
				res.UIDs = append(res.UIDs, ordered(uids, batch)...)
			}
		}
		done, err := c.run(ctx, cmd, nil)
		if err != nil {
			return res, err
		}
		note(done)
	}
	return res, nil
}

func (c *Client) appendOne(cmd *Command, m AppendMessage) {
	if len(m.Flags) > 0 {
		cmd.Flags(m.Flags...)
	}
	if !m.Date.IsZero() {
		cmd.Quoted(m.Date.Format(internalDateLayout))
	}
	// RFC 6855 section 4: under UTF8=ACCEPT a header with 8-bit text is
	// announced as UTF8.
	asUTF8 := m.Reader == nil && slices.Contains(c.c.enabled, "UTF8=ACCEPT") && headerHas8Bit(m.Data)
	if asUTF8 {
		cmd.Atom("UTF8").Open()
	}
	if m.Reader != nil {
		// What a reader holds is not known when the literal is announced, and a
		// literal8 may hold anything where the server takes one.
		if c.c.HasCapability("BINARY") {
			cmd.LiteralReader(m.Reader, m.Size, LiteralAuto)
			if len(cmd.parts) > 0 {
				cmd.parts[len(cmd.parts)-1].binary = true
			}
		} else {
			cmd.LiteralReader(noNUL{m.Reader}, m.Size, LiteralAuto)
		}
	} else {
		cmd.Literal(m.Data, LiteralAuto)
		if asUTF8 || bytes.IndexByte(m.Data, 0) >= 0 {
			cmd.parts[len(cmd.parts)-1].binary = true
		}
	}
	if asUTF8 {
		cmd.Close()
	}
}

// noNUL fails a reader at the first NUL, which no literal may hold.
type noNUL struct{ r io.Reader }

func (n noNUL) Read(p []byte) (int, error) {
	k, err := n.r.Read(p)
	if bytes.IndexByte(p[:k], 0) >= 0 {
		return 0, argumentError("message holds NUL")
	}
	return k, err
}

func headerHas8Bit(data []byte) bool {
	header, _, found := bytes.Cut(data, []byte("\r\n\r\n"))
	if !found {
		header = data
	}
	return strings.IndexFunc(string(header), func(r rune) bool { return r >= 0x80 }) >= 0
}
