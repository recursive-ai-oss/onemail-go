package smtp

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/eml"
)

// DSN asks for delivery status notifications (RFC 3461).
type DSN struct {
	// Return is "FULL" or "HDRS", or empty.
	Return string
	// EnvelopeID identifies the message in the reports.
	EnvelopeID string
	// Notify is used for every recipient: "NEVER", or any of "SUCCESS",
	// "FAILURE" and "DELAY".
	Notify []string
}

type sendConfig struct {
	sender      *string
	recipients  []string
	requireAll  bool
	noDowngrade bool
	requireTLS  bool
	dsn         DSN
}

// SendOption changes one sending.
type SendOption func(*sendConfig)

// WithSender sets the reverse-path, where bounces go; "" is the null
// reverse-path of a report. The default is the address of the Sender field,
// else the first From address.
func WithSender(address string) SendOption {
	return func(c *sendConfig) { c.sender = &address }
}

// WithRecipients sets who receives the message. The default is every address of
// the To, Cc and Bcc fields, each once. Given no address, the message is not
// sent: an empty list never stands for the header's.
func WithRecipients(addresses ...string) SendOption {
	return func(c *sendConfig) { c.recipients = append([]string{}, addresses...) }
}

// WithRequireAllRecipients sends nothing when any recipient is refused. By
// default the message goes to those accepted.
func WithRequireAllRecipients() SendOption { return func(c *sendConfig) { c.requireAll = true } }

// WithoutDowngrade refuses, instead of re-encoding, 8-bit or binary content
// that the server cannot take.
func WithoutDowngrade() SendOption { return func(c *sendConfig) { c.noDowngrade = true } }

// WithRequireTLS sends the message only over TLS to a server that will insist
// on TLS for every further hop (RFC 8689).
func WithRequireTLS() SendOption { return func(c *sendConfig) { c.requireTLS = true } }

// WithDSN asks for delivery status notifications.
func WithDSN(d DSN) SendOption { return func(c *sendConfig) { c.dsn = d } }

// Recipient is what the server said about one recipient.
type Recipient struct {
	Address string
	Reply   Reply
}

// Accepted reports whether the server took the recipient.
func (r Recipient) Accepted() bool { return r.Reply.Code/100 == 2 }

// Temporary reports a refusal that may not last (a 4xx reply).
func (r Recipient) Temporary() bool { return r.Reply.Code/100 == 4 }

// Result is what became of a message. A refused sender, recipient or message is
// part of the result, not an error: see [Result.Err].
type Result struct {
	// Sender is the reply to MAIL FROM.
	Sender Reply
	// Recipients has one entry for each recipient named to the server.
	Recipients []Recipient
	// Data is the final reply, where servers put their queue identifier; nil
	// when no content was sent.
	Data *Reply
	// Downgraded reports that content was re-encoded for the server.
	Downgraded bool
	// Chunking reports that BDAT was used.
	Chunking bool
	// SMTPUTF8 reports that the transaction was internationalised.
	SMTPUTF8 bool
	// Size is the content's length as sent, or -1 when it was not known
	// beforehand.
	Size int64
}

func (r *Result) addresses(accepted bool) []string {
	var out []string
	for _, rc := range r.Recipients {
		if rc.Accepted() == accepted {
			out = append(out, rc.Address)
		}
	}
	return out
}

// Accepted returns the recipients the server took.
func (r *Result) Accepted() []string { return r.addresses(true) }

// Rejected returns the recipients the server refused.
func (r *Result) Rejected() []string { return r.addresses(false) }

// Delivered reports that the server took the message for at least one
// recipient.
func (r *Result) Delivered() bool {
	return r.Data != nil && r.Data.Code/100 == 2 && slices.ContainsFunc(r.Recipients, Recipient.Accepted)
}

// Complete reports that the server took the message for every recipient.
func (r *Result) Complete() bool {
	return r.Delivered() && !slices.ContainsFunc(r.Recipients, func(rc Recipient) bool { return !rc.Accepted() })
}

// Err returns nil when the message was delivered, and otherwise a *[ReplyError]
// of kind ErrNotDelivered with the reply that explains it.
func (r *Result) Err() error {
	if r.Delivered() {
		return nil
	}
	reply := r.Sender
	if r.Data != nil {
		reply = *r.Data
	} else if i := slices.IndexFunc(r.Recipients, func(rc Recipient) bool { return !rc.Accepted() }); i >= 0 && reply.Code/100 == 2 {
		reply = r.Recipients[i].Reply
	}
	return &ReplyError{Kind: ErrNotDelivered, Reply: reply}
}

// plan is everything about a transaction that is settled before it starts.
type plan struct {
	sender     string
	recipients []string
	mail       string
	rcpt       []string
	content    io.Reader
	closer     io.Closer
	chunking   bool
	requireAll bool
	sevenBit   bool // 8-bit content must not be sent
	result     *Result
}

// Send sends one message. An error means that the message was not sent, or
// that its fate is unknown; a refusal by the server is in the Result instead.
// Errors found before the transaction starts, such as a *[FeatureError], leave
// the session usable; use [Client.Err] to tell.
func (c *Client) Send(ctx context.Context, msg *Message, opts ...SendOption) (*Result, error) {
	var sc sendConfig
	for _, o := range slices.Concat(c.conn.cfg.send, opts) {
		o(&sc)
	}
	if err := c.conn.Err(); err != nil {
		return nil, err
	}
	p, err := c.prepare(msg, &sc)
	if err != nil {
		return nil, err
	}
	defer p.closer.Close()
	if msg.stream != nil {
		msg.spent = true
	}
	err = c.transact(ctx, p)
	return p.result, err
}

func ascii(b []byte) bool {
	for len(b) >= 8 {
		if binary.LittleEndian.Uint64(b)&0x8080808080808080 != 0 {
			return false
		}
		b = b[8:]
	}
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// envelope settles the sender and the recipients.
func envelope(h *header, sc *sendConfig) (sender string, recipients []string, err error) {
	var parsed *eml.Message
	if sc.sender == nil || sc.recipients == nil {
		// Lines are read as they are sent, so that the envelope agrees with
		// what was taken out of the header.
		if parsed, err = eml.Parse(Normalize(h.all)); err != nil {
			return "", nil, err
		}
	}
	switch {
	case sc.sender != nil:
		sender = *sc.sender
	default:
		if a, ok := parsed.Sender(); ok && a.Addr != "" {
			sender = a.Addr
		} else if from := parsed.From(); len(from) > 0 && from[0].Addr != "" {
			sender = from[0].Addr
		} else {
			return "", nil, argumentError("the message names no sender")
		}
	}
	recipients = sc.recipients
	if recipients == nil {
		seen := map[string]bool{}
		for _, a := range slices.Concat(parsed.To(), parsed.Cc(), parsed.Bcc()) {
			if key := upper(a.Addr); a.Addr != "" && !seen[key] {
				seen[key] = true
				recipients = append(recipients, a.Addr)
			}
		}
	}
	if len(recipients) == 0 {
		return "", nil, argumentError("the message has no recipient")
	}
	return sender, recipients, nil
}

// prepare makes every check and decision that needs no exchange with the
// server.
func (c *Client) prepare(msg *Message, sc *sendConfig) (p *plan, err error) {
	if msg == nil {
		return nil, argumentError("no message")
	}
	// A tree is examined before it is written, which a second goroutine does.
	var facts facts
	if msg.stream == nil {
		if facts, err = examine(msg, nil); err != nil {
			return nil, err
		}
		msg = msg.rendered()
	}
	h, body, err := msg.open()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil && body != nil {
			body.Close()
		}
	}()
	cfg, caps := c.conn.cfg, c.conn.caps
	p = &plan{requireAll: sc.requireAll, result: &Result{Size: -1}}
	if p.sender, p.recipients, err = envelope(h, sc); err != nil {
		return nil, err
	}
	international := !ascii(h.sent)
	for _, a := range append([]string{p.sender}, p.recipients...) {
		if err := checkAddress(a); err != nil {
			return nil, err
		}
		international = international || !ascii([]byte(a))
	}

	if msg.stream != nil {
		if facts, err = examine(msg, h); err != nil {
			return nil, err
		}
	}
	international = international || facts.international

	if sc.requireTLS && (!c.conn.Secure() || !caps.Has("REQUIRETLS")) {
		return nil, &FeatureError{Feature: "REQUIRETLS"}
	}
	if (sc.dsn.Return != "" || sc.dsn.EnvelopeID != "" || len(sc.dsn.Notify) > 0) && !caps.Has("DSN") {
		return nil, &FeatureError{Feature: "DSN"}
	}
	if international && !caps.Has("SMTPUTF8") {
		return nil, &FeatureError{Feature: "SMTPUTF8"}
	}

	p.chunking = caps.Has("CHUNKING") && !cfg.noChunking
	binaryOK := p.chunking && caps.Has("BINARYMIME")
	eightOK := caps.Has("8BITMIME")
	binary := facts.binary && binaryOK

	// wrap applies the line ending rule. Binary content is never rewritten.
	wrap := func(r io.Reader) io.Reader {
		if cfg.noNormalize || binary {
			return r
		}
		return &crlfReader{r: r}
	}
	content := func(h *header, body io.Reader) io.Reader {
		return wrap(io.MultiReader(bytes.NewReader(h.sent), body))
	}

	size, eight := int64(-1), false
	// A message held in memory whose line ends need no change is measured and
	// sent from its own bytes.
	var held []byte
	if msg.data != nil && msg.tree == nil && (cfg.noNormalize || binary || normalized(msg.data)) {
		held = msg.data[len(h.all):]
		size, eight = int64(len(h.sent)+len(held)), !ascii(h.sent) || !ascii(held)
	}
	if held != nil && !(facts.binary && !binaryOK || eight && !eightOK) {
		body.Close()
		body = io.NopCloser(nil)
		p.content = io.MultiReader(bytes.NewReader(h.sent), bytes.NewReader(held))
	} else if msg.stream == nil {
		if size, eight, err = measure(content(h, body)); err != nil {
			return nil, err
		}
		body.Close()
		if facts.binary && !binaryOK || eight && !eightOK {
			if sc.noDowngrade || facts.signed {
				return nil, ErrDowngradeRefused
			}
			h, body, err = msg.open()
			if err != nil {
				return nil, err
			}
			// Line endings are settled before the parts are read, except when
			// there are binary ones: those are encoded first, byte for byte.
			from := io.MultiReader(bytes.NewReader(h.sent), body)
			if !facts.binary {
				from = wrap(from)
			}
			copied, rerr := io.ReadAll(from)
			body.Close()
			if rerr != nil {
				return nil, rerr
			}
			if copied, err = downgrade(copied, !eightOK); err != nil {
				return nil, err
			}
			if facts.binary && !cfg.noNormalize {
				copied = Normalize(copied)
			}
			size, eight = int64(len(copied)), !ascii(copied)
			if eight && !eightOK {
				return nil, fmt.Errorf("%w: 8-bit content remains outside the parts", ErrDowngradeRefused)
			}
			p.result.Downgraded = true
			body = io.NopCloser(nil)
			p.content = bytes.NewReader(copied)
		} else {
			if h, body, err = msg.open(); err != nil {
				return nil, err
			}
			p.content = content(h, body)
		}
	} else {
		if facts.binary && !binaryOK {
			return nil, fmt.Errorf("%w: binary content from a reader", ErrDowngradeRefused)
		}
		if msg.size >= 0 {
			size = max(msg.size-int64(len(h.all)-len(h.sent)), 0)
		}
		p.content = content(h, body)
		p.sevenBit = !eightOK
		// Only the header has been seen: the parts are examined as they go.
		if facts.composite && !binary {
			watch := watchBinary(p.content)
			p.content, body = watch, watch
		}
	}
	p.closer = body
	p.result.Size = size
	if limit, ok := caps.MaxSize(); ok && size > limit {
		return nil, &SizeError{Size: size, Limit: limit}
	}

	o := MailOptions{SMTPUTF8: international, RequireTLS: sc.requireTLS, Return: sc.dsn.Return, EnvelopeID: sc.dsn.EnvelopeID}
	if caps.Has("SIZE") && size > 0 {
		o.Size = size
	}
	switch {
	case binary:
		o.Body = "BINARYMIME"
	case eightOK && (eight || msg.stream != nil):
		o.Body = "8BITMIME"
	}
	p.result.SMTPUTF8 = international
	if p.mail, err = MailCommand(p.sender, o); err != nil {
		return nil, err
	}
	for _, r := range p.recipients {
		line, err := RcptCommand(r, RcptOptions{Notify: sc.dsn.Notify})
		if err != nil {
			return nil, err
		}
		p.rcpt = append(p.rcpt, line)
	}
	return p, nil
}

// measure reads content through, counting it and looking for 8-bit bytes.
func measure(r io.Reader) (size int64, eight bool, err error) {
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		size += int64(n)
		eight = eight || !ascii(buf[:n])
		if err == io.EOF {
			return size, eight, nil
		}
		if err != nil {
			return 0, false, err
		}
	}
}

// pipelineGroup bounds the commands in flight, so that the replies cannot fill
// the connection while commands are still being written.
const pipelineGroup = 64

func positive(r Reply) bool { return r.Code/100 == 2 }

func (c *Client) transact(ctx context.Context, p *plan) error {
	conn, res := c.conn, p.result
	res.Chunking = p.chunking
	pipelining := conn.caps.Has("PIPELINING") && !conn.cfg.noPipelining
	var data *Reply // the reply to DATA
	if pipelining {
		lines := append([]string{p.mail}, p.rcpt...)
		withData := !p.chunking && !p.requireAll
		if withData {
			lines = append(lines, "DATA")
		}
		var replies []Reply
		for group := range slices.Chunk(lines, pipelineGroup) {
			r, err := conn.Pipeline(ctx, group...)
			replies = append(replies, r...)
			if err != nil {
				if len(replies) > 0 {
					res.Sender = replies[0]
				}
				return err
			}
		}
		res.Sender = replies[0]
		for i, r := range p.recipients {
			res.Recipients = append(res.Recipients, Recipient{r, replies[i+1]})
		}
		if withData {
			data = &replies[len(replies)-1]
		}
	} else {
		var err error
		if res.Sender, err = conn.roundTrip(ctx, p.mail); err != nil {
			return err
		}
		if !positive(res.Sender) {
			return conn.Err()
		}
		for i, line := range p.rcpt {
			r, err := conn.roundTrip(ctx, line)
			if err != nil {
				return err
			}
			res.Recipients = append(res.Recipients, Recipient{p.recipients[i], r})
		}
	}

	accepted := len(res.Accepted())
	if !positive(res.Sender) || accepted == 0 || p.requireAll && accepted < len(p.rcpt) {
		if data != nil && data.Code == 354 {
			// RFC 2920 section 3.1: a server that asks for content it should
			// not is given an empty message.
			if _, err := conn.roundTrip(ctx, "."); err != nil {
				return err
			}
		}
		return c.abandon(ctx)
	}
	if p.chunking {
		return c.sendChunks(ctx, p)
	}
	if data == nil {
		r, err := conn.roundTrip(ctx, "DATA")
		if err != nil {
			return err
		}
		data = &r
	}
	if data.Code != 354 {
		res.Data = data
		return c.abandon(ctx)
	}
	return c.sendData(ctx, p)
}

// abandon ends a transaction that will carry no message. A failure here does
// not change what became of the message, and leaves the session unusable.
func (c *Client) abandon(ctx context.Context) error {
	if c.conn.Err() == nil {
		c.conn.Command(ctx, "RSET", "")
	}
	return nil
}

func (c *Client) sendData(ctx context.Context, p *plan) error {
	w := c.conn.dataWriter(ctx)
	n := int64(32 << 10)
	if size := p.result.Size; size >= 0 {
		// One byte more, so that the end is seen without growing.
		n = min(n, size+1)
	}
	buf := make([]byte, max(n, 512))
	for {
		n, err := p.content.Read(buf)
		if p.sevenBit && !ascii(buf[:n]) {
			return c.abort(fmt.Errorf("%w: 8-bit content from a reader", ErrDowngradeRefused))
		}
		if _, werr := w.Write(buf[:n]); werr != nil {
			return werr
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			// The content cannot be completed and DATA has no way to take it
			// back.
			return c.abort(err)
		}
	}
	r, err := w.Finish()
	if err != nil {
		return err
	}
	p.result.Data = &r
	return nil
}

// fill reads a whole chunk, or what is left.
func fill(r io.Reader, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		k, err := r.Read(buf[n:])
		n += k
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func (c *Client) sendChunks(ctx context.Context, p *plan) error {
	size := c.conn.cfg.chunkSize
	// One chunk is read ahead, to know which one is the last.
	cur, next := make([]byte, size), make([]byte, size)
	n, err := fill(p.content, cur)
	for {
		var m int
		if err == nil {
			m, err = fill(p.content, next)
		}
		if err != nil && err != io.EOF {
			return c.abort(err)
		}
		last := err == io.EOF && m == 0
		if p.sevenBit && !ascii(cur[:n]) {
			return c.abort(fmt.Errorf("%w: 8-bit content from a reader", ErrDowngradeRefused))
		}
		if err := c.conn.BDAT(ctx, cur[:n], last); err != nil {
			return err
		}
		r, rerr := c.conn.ReadReply(ctx)
		if rerr != nil {
			return rerr
		}
		if !positive(r) {
			p.result.Data = &r
			return c.abandon(ctx)
		}
		if last {
			p.result.Data = &r
			return nil
		}
		cur, next, n = next, cur, m
	}
}

// keyword folds a header or media type name.
func keyword(s string) string { return strings.ToLower(s) }

// abort gives up in the middle of a message. Closing is what tells the server
// to discard what it has.
func (c *Client) abort(err error) error {
	err = c.conn.w.Fail(err)
	c.conn.Close()
	return err
}
