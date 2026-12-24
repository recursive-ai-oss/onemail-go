package imap

import (
	"context"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// Mailbox is what is known about the selected mailbox. It holds counters only,
// never a table of messages, so a mailbox of any size costs the same. A program
// that keeps its own per-message state applies the events to it.
type Mailbox struct {
	Name           string
	Exists, Recent uint32
	UIDValidity    uint32
	UIDNext        uint32
	FirstUnseen    uint32
	Flags          []string
	PermanentFlags []string
	HighestModSeq  uint64
	NoModSeq       bool
	MailboxID      string
	ReadOnly       bool
	// Resync is what a QResync select reported: messages expunged since, and
	// those whose flags changed.
	Resync []Event
}

// EventKind names a change the server reported.
type EventKind string

// The kinds of event.
const (
	// EventExists gives the number of messages in Count.
	EventExists EventKind = "exists"
	// EventRecent gives the number of recent messages in Count.
	EventRecent EventKind = "recent"
	// EventExpunge says the message with sequence number Number is gone; those
	// after it move down by one.
	EventExpunge EventKind = "expunge"
	// EventVanished says the messages in UIDs are gone; Earlier, that they went
	// before the mailbox was selected.
	EventVanished EventKind = "vanished"
	// EventFetch carries a message's new data, usually its flags.
	EventFetch EventKind = "fetch"
	// EventFlags says the mailbox's list of flags changed.
	EventFlags EventKind = "mailbox-flags"
	// EventBye says the server is closing the connection, with its Text.
	EventBye EventKind = "bye"
)

// Event is a change the server reported.
type Event struct {
	Kind    EventKind
	Count   uint32
	Number  uint32
	UIDs    SeqSet
	Earlier bool
	Fetch   *FetchData
	Text    string
}

// Mailbox returns a copy of the selected mailbox's state, or nil when none is
// selected.
func (c *Client) Mailbox() *Mailbox {
	if c.mailbox == nil {
		return nil
	}
	m := *c.mailbox
	m.Flags, m.PermanentFlags = slices.Clone(m.Flags), slices.Clone(m.PermanentFlags)
	m.Resync = slices.Clone(m.Resync)
	return &m
}

const maxPendingEvents = 100_000

func (c *Client) emit(e Event) {
	if !c.connected {
		return
	}
	if m := c.mailbox; c.resync && m != nil && (e.Kind == EventFetch || e.Kind == EventVanished) && len(m.Resync) < min(maxPendingEvents, c.c.cfg.limits.MaxItems) {
		m.Resync = append(m.Resync, e)
	}
	if c.capture != nil && len(*c.capture) < maxPendingEvents {
		*c.capture = append(*c.capture, e)
	}
	if h := c.c.cfg.events; h != nil {
		h(e)
	}
}

// observe is where every response of the connection passes, so that the
// mailbox is kept up to date whichever command is running.
func (c *Client) observe(r *Response) {
	if r.Kind == Continuation {
		return
	}
	m := c.mailbox
	if m == nil {
		m = &Mailbox{} // kept nowhere
	}
	if r.Status != "" {
		if r.Kind == Untagged && r.Status == "BYE" {
			c.emit(Event{Kind: EventBye, Text: r.Text})
		}
		if r.Code != nil && c.mailbox != nil {
			c.observeCode(m, r.Code)
		}
		return
	}
	if r.Kind != Untagged {
		return
	}
	switch r.Name {
	case "EXISTS":
		if r.HasNumber {
			m.Exists = r.Number
			c.emit(Event{Kind: EventExists, Count: r.Number})
		}
	case "RECENT":
		if r.HasNumber {
			m.Recent = r.Number
			c.emit(Event{Kind: EventRecent, Count: r.Number})
		}
	case "EXPUNGE":
		if r.HasNumber {
			if m.Exists > 0 {
				m.Exists--
			}
			c.emit(Event{Kind: EventExpunge, Number: r.Number})
		}
	case "VANISHED":
		if uids, earlier, ok := r.Vanished(); ok {
			if !earlier {
				m.Exists -= uint32(min(uint64(m.Exists), uids.Count(0)))
			}
			c.emit(Event{Kind: EventVanished, UIDs: uids, Earlier: earlier})
		}
	case "FLAGS":
		if len(r.Data) > 0 && r.Data[0].Kind == KindList {
			m.Flags = atoms(r.Data[0].List)
			c.emit(Event{Kind: EventFlags})
		}
	case "FETCH":
		if !c.fetching {
			if f, ok := r.Fetch(); ok {
				c.emit(Event{Kind: EventFetch, Fetch: f})
			}
		}
	}
}

func (c *Client) observeCode(m *Mailbox, code *ResponseCode) {
	var first Value
	if len(code.Args) > 0 {
		first = code.Args[0]
	}
	num := func(dst *uint32) {
		if n, ok := number32(first); ok {
			*dst = n
		}
	}
	switch code.Name {
	case "UIDVALIDITY":
		num(&m.UIDValidity)
	case "UIDNEXT":
		num(&m.UIDNext)
	case "UNSEEN":
		num(&m.FirstUnseen)
	case "HIGHESTMODSEQ":
		if n, ok := first.Number(); ok {
			m.HighestModSeq, m.NoModSeq = n, false
		}
	case "NOMODSEQ":
		m.HighestModSeq, m.NoModSeq = 0, true
	case "PERMANENTFLAGS":
		m.PermanentFlags = atoms(first.List)
	case "MAILBOXID":
		m.MailboxID = single(first).Text()
	case "READ-ONLY":
		m.ReadOnly = true
	case "READ-WRITE":
		m.ReadOnly = false
	case "CLOSED":
		// RFC 7162 section 3.2.11: what came before belongs to the mailbox
		// that was selected until now.
		*m = Mailbox{Name: m.Name, ReadOnly: m.ReadOnly}
	}
}

type selectConfig struct {
	readOnly, condStore bool
	qresync             bool
	uidValidity         uint32
	modSeq              uint64
	known               SeqSet
}

// SelectOption changes how a mailbox is selected.
type SelectOption func(*selectConfig)

// ReadOnly selects with EXAMINE.
func ReadOnly() SelectOption { return func(c *selectConfig) { c.readOnly = true } }

// CondStore asks for modification sequences (RFC 7162). It is left out when
// the server does not offer CONDSTORE.
func CondStore() SelectOption { return func(c *selectConfig) { c.condStore = true } }

// QResync resynchronises a cached mailbox (RFC 7162 section 3.2.5): the server
// reports, in Mailbox.Resync, what changed since modSeq. known are the cached
// UIDs, or the zero SeqSet. When UIDValidity has changed the cache is void and
// nothing is reported. QRESYNC is enabled first if need be.
func QResync(uidValidity uint32, modSeq uint64, known SeqSet) SelectOption {
	return func(c *selectConfig) {
		c.qresync, c.uidValidity, c.modSeq, c.known = true, uidValidity, modSeq, known
	}
}

// Select opens a mailbox. When it fails no mailbox is selected.
func (c *Client) Select(ctx context.Context, name string, opts ...SelectOption) (*Mailbox, error) {
	if c.busy {
		return nil, ErrBusy
	}
	var s selectConfig
	for _, o := range opts {
		o(&s)
	}
	verb := "SELECT"
	if s.readOnly {
		verb = "EXAMINE"
	}
	cmd := NewCommand(verb).Mailbox(name)
	if s.qresync {
		if err := c.need("QRESYNC"); err != nil {
			return nil, err
		}
		if s.uidValidity == 0 || s.modSeq == 0 {
			return nil, argumentError("QRESYNC needs a UIDVALIDITY and a mod-sequence")
		}
		cmd.Open().Atom("QRESYNC").Open().Number(uint64(s.uidValidity)).Number(s.modSeq)
		// A set built from a number that no message has is refused, not left out.
		if !s.known.IsEmpty() || s.known.bad {
			cmd.Set(s.known)
		}
		cmd.Close().Close()
	} else if s.condStore && c.c.HasCapability("CONDSTORE") {
		cmd.Open().Atom("CONDSTORE").Close()
	}
	if err := cmd.Err(); err != nil {
		return nil, err
	}
	if s.qresync && !slices.Contains(c.c.enabled, "QRESYNC") {
		if _, err := c.Enable(ctx, "QRESYNC"); err != nil {
			return nil, err
		}
	}
	c.mailbox = &Mailbox{Name: name, ReadOnly: s.readOnly}
	c.resync = s.qresync
	defer func() { c.resync = false }()
	if _, err := c.run(ctx, cmd, nil); err != nil {
		c.mailbox = nil
		return nil, err
	}
	return c.Mailbox(), nil
}

// Unselect leaves the mailbox without expunging (UNSELECT, RFC 3691).
func (c *Client) Unselect(ctx context.Context) error {
	if err := c.need("UNSELECT"); err != nil {
		return err
	}
	return c.leave(ctx, "UNSELECT")
}

// CloseMailbox sends CLOSE, which expunges the messages marked deleted and
// leaves the mailbox.
func (c *Client) CloseMailbox(ctx context.Context) error { return c.leave(ctx, "CLOSE") }

func (c *Client) leave(ctx context.Context, command string) error {
	err := c.simple(ctx, NewCommand(command))
	if err == nil {
		c.mailbox = nil
	}
	return err
}

// StatusItem values name the attributes STATUS can ask for.
const (
	StatusMessages      = "MESSAGES"
	StatusRecent        = "RECENT"
	StatusUIDNext       = "UIDNEXT"
	StatusUIDValidity   = "UIDVALIDITY"
	StatusUnseen        = "UNSEEN"
	StatusDeleted       = "DELETED"
	StatusSize          = "SIZE"
	StatusHighestModSeq = "HIGHESTMODSEQ"
	StatusAppendLimit   = "APPENDLIMIT"
)

func (c *Client) statusItems(cmd *Command, items []string) error {
	if len(items) == 0 {
		items = []string{StatusMessages, StatusUIDNext, StatusUIDValidity, StatusUnseen}
		if !c.c.onlyRev2() {
			items = append(items, StatusRecent)
		}
	}
	cmd.Open()
	for _, item := range items {
		switch upper(item) {
		case StatusHighestModSeq:
			if err := c.need("CONDSTORE"); err != nil {
				return err
			}
		case StatusSize:
			if err := c.need("STATUS=SIZE"); err != nil {
				return err
			}
		}
		if !isAtom(item) {
			return argumentError("not a STATUS attribute")
		}
		cmd.Atom(upper(item))
	}
	cmd.Close()
	return nil
}

func statusNumbers(items []StatusItem) map[string]uint64 {
	out := map[string]uint64{}
	for _, i := range items {
		if n, ok := i.Value.Number(); ok {
			out[i.Name] = n
		}
	}
	return out
}

// Status asks about a mailbox without selecting it. With no items it asks for
// the message counts, UIDNEXT and UIDVALIDITY. The result holds the numbers
// the server reported, by upper-case attribute name.
func (c *Client) Status(ctx context.Context, name string, items ...string) (map[string]uint64, error) {
	cmd := NewCommand("STATUS").Mailbox(name)
	if err := c.statusItems(cmd, items); err != nil {
		return nil, err
	}
	out := map[string]uint64{}
	skipped := false
	_, err := c.run(ctx, cmd, func(r *Response) {
		if _, _, ok := r.MailboxStatus(); !ok && r.Name == "STATUS" && literalSkipped(r) {
			skipped = true
		}
		if mailbox, items, ok := r.MailboxStatus(); ok && sameMailbox(mailbox, name) {
			out = statusNumbers(items)
		}
	})
	if err == nil && skipped {
		err = c.skippedName()
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func literalSkipped(r *Response) bool {
	return slices.ContainsFunc(r.Defects, func(d item.Defect) bool { return d.Code == DefectLiteralSkipped })
}

// skippedName reports a mailbox that is missing from an answer because its name
// was over MaxBufferedLiteral. The session goes on.
func (c *Client) skippedName() error {
	return &item.LimitError{Limit: "buffered literal", Max: c.c.cfg.limits.MaxBufferedLiteral}
}

// sameMailbox compares names as a server does: INBOX has no case.
func sameMailbox(a, b string) bool {
	return a == b || equalFold(a, "INBOX") && equalFold(b, "INBOX")
}

// MailboxInfo is one mailbox of a listing.
type MailboxInfo struct {
	Name string
	// Delimiter separates the levels of the hierarchy; "" when there is none.
	Delimiter  string
	Attributes []string
	// SpecialUse is the use of RFC 6154, in lower case, such as "sent", or "".
	SpecialUse string
	// Status is filled when ListStatus was asked and the server can.
	Status map[string]uint64
}

type listConfig struct {
	subscribed, children, noSpecialUse bool
	status                             []string
}

// ListOption changes what a listing asks for.
type ListOption func(*listConfig)

// ListSubscribed lists subscribed mailboxes only.
func ListSubscribed() ListOption { return func(c *listConfig) { c.subscribed = true } }

// ListChildren asks whether mailboxes have children (RFC 5258).
func ListChildren() ListOption { return func(c *listConfig) { c.children = true } }

// ListStatus asks for STATUS attributes with the listing (RFC 5819). Without
// LIST-STATUS the mailboxes have none.
func ListStatus(items ...string) ListOption { return func(c *listConfig) { c.status = items } }

// ListWithoutSpecialUse does not ask for special-use attributes, which a
// listing otherwise does when the server can (RFC 6154).
func ListWithoutSpecialUse() ListOption { return func(c *listConfig) { c.noSpecialUse = true } }

var specialUses = []string{`\All`, `\Archive`, `\Drafts`, `\Flagged`, `\Important`, `\Junk`, `\Sent`, `\Trash`}

// List returns the mailboxes that match pattern under reference. "*" matches
// anything and "%" anything but the delimiter. Extensions the server does not
// offer are left out. At most Limits.MaxItems mailboxes are accepted.
func (c *Client) List(ctx context.Context, reference, pattern string, opts ...ListOption) ([]MailboxInfo, error) {
	var l listConfig
	for _, o := range opts {
		o(&l)
	}
	extended := c.c.HasCapability("LIST-EXTENDED")
	verb := "LIST"
	if l.subscribed && !extended {
		verb = "LSUB"
	}
	cmd := NewCommand(verb)
	if l.subscribed && extended {
		cmd.Open().Atom("SUBSCRIBED").Close()
	}
	cmd.Mailbox(reference).Mailbox(pattern)
	if extended {
		special := !l.noSpecialUse && c.c.HasCapability("SPECIAL-USE")
		status := len(l.status) > 0 && c.c.HasCapability("LIST-STATUS")
		if l.children || special || status {
			cmd.Atom("RETURN").Open()
			if l.children {
				cmd.Atom("CHILDREN")
			}
			if special {
				cmd.Atom("SPECIAL-USE")
			}
			if status {
				cmd.Atom("STATUS")
				if err := c.statusItems(cmd, l.status); err != nil {
					return nil, err
				}
			}
			cmd.Close()
		}
	}
	var out []MailboxInfo
	statuses := map[string]map[string]uint64{}
	kept := c.c.budget()
	skipped := false
	_, err := c.run(ctx, cmd, func(r *Response) {
		if _, ok := r.List(); !ok && r.Name == verb && literalSkipped(r) {
			skipped = true
		}
		if !kept.take(r) {
			return
		}
		if mailbox, items, ok := r.MailboxStatus(); ok {
			statuses[mailbox] = statusNumbers(items)
		}
		if d, ok := r.List(); ok && r.Name == verb {
			info := MailboxInfo{Name: d.Name, Delimiter: d.Delimiter, Attributes: d.Attributes}
			for _, use := range specialUses {
				if containsFold(d.Attributes, use) {
					info.SpecialUse = lower(strings.TrimPrefix(use, `\`))
					break
				}
			}
			out = append(out, info)
		}
	})
	if err == nil {
		err = kept.err()
	}
	if err == nil && skipped {
		err = c.skippedName()
	}
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Status = statuses[out[i].Name]
	}
	return out, nil
}

// Create makes a mailbox.
func (c *Client) Create(ctx context.Context, name string) error {
	return c.simple(ctx, NewCommand("CREATE").Mailbox(name))
}

// Delete removes a mailbox.
func (c *Client) Delete(ctx context.Context, name string) error {
	return c.simple(ctx, NewCommand("DELETE").Mailbox(name))
}

// Rename renames a mailbox.
func (c *Client) Rename(ctx context.Context, name, to string) error {
	return c.simple(ctx, NewCommand("RENAME").Mailbox(name).Mailbox(to))
}

// Subscribe adds a mailbox to the subscriptions.
func (c *Client) Subscribe(ctx context.Context, name string) error {
	return c.simple(ctx, NewCommand("SUBSCRIBE").Mailbox(name))
}

// Unsubscribe removes a mailbox from the subscriptions.
func (c *Client) Unsubscribe(ctx context.Context, name string) error {
	return c.simple(ctx, NewCommand("UNSUBSCRIBE").Mailbox(name))
}
