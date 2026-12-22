package imap

import (
	"bytes"
	"context"
	"io"
	"iter"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/eml"
)

// Message is one result of a fetch.
type Message struct{ FetchData }

// Section returns the content of BODY[spec], such as "" for the whole message,
// "HEADER", "TEXT", "1.2", "1.MIME" or "HEADER.FIELDS", without regard to
// case. It reports false when the server did not send it, sent NIL, or sent
// more than MaxBufferedLiteral.
func (m *Message) Section(spec string) ([]byte, bool) { return m.section("BODY[", spec) }

// Binary is Section for BINARY[part] (RFC 3516), the content decoded.
func (m *Message) Binary(part string) ([]byte, bool) { return m.section("BINARY[", part) }

// Source returns the whole message, when FetchSource asked for it.
func (m *Message) Source() ([]byte, bool) { return m.Section("") }

func (m *Message) section(kind, spec string) ([]byte, bool) {
	for _, s := range m.Sections {
		if s.Present() && sectionIs(s.Name, kind, upper(spec)) {
			return s.Value.Data, true
		}
	}
	return nil, false
}

// sectionIs reports whether the item name is kind+spec+"]", with any origin
// after it, and for HEADER.FIELDS any list of names inside it.
func sectionIs(name, kind, spec string) bool {
	rest, ok := strings.CutPrefix(upper(name), kind)
	if !ok {
		return false
	}
	end := strings.LastIndexByte(rest, ']')
	if end < 0 {
		return false
	}
	got := rest[:end]
	if strings.HasSuffix(spec, "HEADER.FIELDS") || strings.HasSuffix(spec, "HEADER.FIELDS.NOT") {
		got, _, _ = strings.Cut(got, " ")
	}
	return got == spec
}

// SectionRequest asks for one section of a message.
type SectionRequest struct {
	// Section is the specifier inside BODY[...]; "" is the whole message.
	// With Binary it is a part number.
	Section string
	// Offset and Count ask for part of it; a Count of 0 asks for all.
	Offset, Count int64
	// Binary asks the server to decode the transfer encoding (RFC 3516).
	Binary bool
}

// item writes the request as a FETCH item.
func (s SectionRequest) item(peek bool) (string, error) {
	for i := 0; i < len(s.Section); i++ {
		c := s.Section[i]
		if c < ' ' || c >= 0x7f || strings.IndexByte(`[]<>{}"\`, c) >= 0 {
			return "", argumentError("not a section specifier")
		}
	}
	if s.Binary && strings.Trim(s.Section, "0123456789.") != "" {
		return "", argumentError("BINARY takes a part number")
	}
	if s.Offset < 0 || s.Count < 0 || s.Count == 0 && s.Offset != 0 {
		return "", argumentError("not a range")
	}
	item := "BODY"
	if s.Binary {
		item = "BINARY"
	}
	if peek {
		item += ".PEEK"
	}
	item += "[" + s.Section + "]"
	if s.Count > 0 {
		item += "<" + strconv.FormatInt(s.Offset, 10) + "." + strconv.FormatInt(s.Count, 10) + ">"
	}
	return item, nil
}

type fetchConfig struct {
	items              map[string]bool
	fields             []string
	header             bool
	source             bool
	sections           []SectionRequest
	changedSince       *uint64
	vanished, markSeen bool
}

// FetchOption says what to fetch.
type FetchOption func(*fetchConfig)

func want(name string) FetchOption { return func(c *fetchConfig) { c.items[name] = true } }

// FetchUID asks for unique identifiers.
func FetchUID() FetchOption { return want("UID") }

// FetchFlags asks for flags.
func FetchFlags() FetchOption { return want("FLAGS") }

// FetchInternalDate asks for the date the server received each message.
func FetchInternalDate() FetchOption { return want("INTERNALDATE") }

// FetchSize asks for RFC822.SIZE.
func FetchSize() FetchOption { return want("RFC822.SIZE") }

// FetchEnvelope asks for the envelope.
func FetchEnvelope() FetchOption { return want("ENVELOPE") }

// FetchStructure asks for BODYSTRUCTURE.
func FetchStructure() FetchOption { return want("BODYSTRUCTURE") }

// FetchModSeq asks for modification sequences; it needs CONDSTORE.
func FetchModSeq() FetchOption { return want("MODSEQ") }

// FetchObjectIDs asks for EMAILID and THREADID; it needs OBJECTID.
func FetchObjectIDs() FetchOption { return want("EMAILID") }

// FetchSource asks for the whole message, BODY[].
func FetchSource() FetchOption { return func(c *fetchConfig) { c.source = true } }

// FetchHeader asks for the header, BODY[HEADER].
func FetchHeader() FetchOption { return func(c *fetchConfig) { c.header = true } }

// FetchHeaderFields asks for the named header fields.
func FetchHeaderFields(names ...string) FetchOption {
	return func(c *fetchConfig) { c.fields = append(c.fields, names...) }
}

// FetchSection asks for one section.
func FetchSection(s SectionRequest) FetchOption {
	return func(c *fetchConfig) { c.sections = append(c.sections, s) }
}

// ChangedSince limits the fetch to messages changed after modSeq (RFC 7162).
func ChangedSince(modSeq uint64) FetchOption {
	return func(c *fetchConfig) { c.changedSince = &modSeq }
}

// WithVanished, with ChangedSince on a set of UIDs, also reports as events the
// messages expunged since; it needs QRESYNC to have been enabled.
func WithVanished() FetchOption { return func(c *fetchConfig) { c.vanished = true } }

// MarkSeen lets fetching content set \Seen. By default it does not.
func MarkSeen() FetchOption { return func(c *fetchConfig) { c.markSeen = true } }

// fetchOrder is the order items are asked in.
var fetchOrder = []string{"UID", "FLAGS", "INTERNALDATE", "RFC822.SIZE", "ENVELOPE", "BODYSTRUCTURE", "MODSEQ", "EMAILID"}

func fetchCommand(set SeqSet) *Command {
	if set.IsUID() {
		return NewCommand("UID FETCH").Set(set)
	}
	return NewCommand("FETCH").Set(set)
}

func (c *Client) fetchRequest(set SeqSet, opts []FetchOption) (*Command, error) {
	f := fetchConfig{items: map[string]bool{}}
	for _, o := range opts {
		o(&f)
	}
	var items []string
	for _, name := range fetchOrder {
		if !f.items[name] {
			continue
		}
		items = append(items, name)
		if name == "EMAILID" {
			items = append(items, "THREADID")
		}
	}
	if f.source {
		f.sections = append(f.sections, SectionRequest{})
	}
	if f.header {
		f.sections = append(f.sections, SectionRequest{Section: "HEADER"})
	}
	if len(f.fields) > 0 {
		for _, name := range f.fields {
			if !isAtom(name) || strings.ContainsAny(name, ":[]<>") {
				return nil, argumentError("not a header field name")
			}
		}
		f.sections = append(f.sections, SectionRequest{Section: "HEADER.FIELDS (" + strings.Join(f.fields, " ") + ")"})
	}
	for _, s := range f.sections {
		item, err := s.item(!f.markSeen)
		if err != nil {
			return nil, err
		}
		if s.Binary {
			if err := c.need("BINARY"); err != nil {
				return nil, err
			}
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		items = []string{"UID", "FLAGS"}
	}
	if f.items["MODSEQ"] || f.changedSince != nil {
		if !c.c.HasCapability("QRESYNC") {
			if err := c.need("CONDSTORE"); err != nil {
				return nil, err
			}
		}
	}
	if f.items["EMAILID"] {
		if err := c.need("OBJECTID"); err != nil {
			return nil, err
		}
	}
	cmd := fetchCommand(set).Raw("(" + strings.Join(items, " ") + ")")
	if f.changedSince != nil {
		cmd.Open().Atom("CHANGEDSINCE").Number(*f.changedSince)
		if f.vanished {
			if err := c.need("QRESYNC"); err != nil {
				return nil, err
			}
			if !set.IsUID() {
				return nil, argumentError("VANISHED needs a set of UIDs")
			}
			cmd.Atom("VANISHED")
		}
		cmd.Close()
	} else if f.vanished {
		return nil, argumentError("WithVanished needs ChangedSince")
	}
	return cmd, cmd.Err()
}

// Fetch fetches the messages of set, one result for each FETCH response as it
// is read, so that memory holds one message at a time. The server chooses the
// order and may leave out messages that are gone. Content is fetched with
// BODY.PEEK unless MarkSeen is given. With no option it asks for UIDs and
// flags.
//
// Leaving the loop early reads and discards the rest of the answer, so the
// client stays usable. While the loop runs other commands fail with ErrBusy.
// A change of another message's flags that the server reports in the middle
// comes as a result too.
func (c *Client) Fetch(ctx context.Context, set SeqSet, opts ...FetchOption) iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		if c.busy {
			yield(nil, ErrBusy)
			return
		}
		cmd, err := c.fetchRequest(set, opts)
		if err != nil {
			yield(nil, err)
			return
		}
		stopped := false
		err = c.fetch(ctx, cmd, nil, func(r *Response) {
			if stopped {
				return
			}
			f, ok := r.Fetch()
			if !ok {
				return
			}
			f.Defects = append(r.Defects, f.Defects...)
			if !yield(&Message{*f}, nil) {
				stopped = true
				c.c.SetLiteralHandler(discardLiteral)
			}
		})
		if err != nil && !stopped {
			yield(nil, err)
		}
	}
}

func discardLiteral(Literal, io.Reader) (bool, error) { return true, nil }

// fetch runs a FETCH command with the client marked busy.
func (c *Client) fetch(ctx context.Context, cmd *Command, literals LiteralHandler, each func(*Response)) error {
	if c.busy {
		return ErrBusy
	}
	c.busy, c.fetching = true, true
	c.c.SetLiteralHandler(literals)
	defer func() {
		c.busy, c.fetching = false, false
		c.c.SetLiteralHandler(nil)
	}()
	res, err := c.c.ExecuteFunc(ctx, cmd, each)
	if err != nil {
		return err
	}
	if res.Status != "OK" {
		return &CommandError{cmd.name, res}
	}
	return nil
}

type downloadConfig struct {
	request SectionRequest
}

// DownloadOption changes what is downloaded.
type DownloadOption func(*downloadConfig)

// Range downloads count bytes from offset.
func Range(offset, count int64) DownloadOption {
	return func(c *downloadConfig) { c.request.Offset, c.request.Count = offset, count }
}

// Decoded downloads BINARY[section], with the transfer encoding removed by the
// server (RFC 3516).
func Decoded() DownloadOption { return func(c *downloadConfig) { c.request.Binary = true } }

// Download copies one section of the message with the unique identifier uid to
// w as it arrives, without holding it, and returns the number of bytes written.
// section is as in SectionRequest; "" is the whole message. When the server
// sends no content it fails with ErrNoContent. \Seen is not set.
func (c *Client) Download(ctx context.Context, uid uint32, section string, w io.Writer, opts ...DownloadOption) (int64, error) {
	d := downloadConfig{request: SectionRequest{Section: section}}
	for _, o := range opts {
		o(&d)
	}
	item, err := d.request.item(true)
	if err != nil {
		return 0, err
	}
	if d.request.Binary {
		if err := c.need("BINARY"); err != nil {
			return 0, err
		}
	}
	cmd := fetchCommand(UIDs(uid)).Raw("(" + item + ")")
	if err := cmd.Err(); err != nil {
		return 0, err
	}
	kind := "BODY["
	if d.request.Binary {
		kind = "BINARY["
	}
	spec := upper(section)
	var n int64
	var werr error
	got := false
	copyTo := func(r io.Reader) {
		got = true
		var written int64
		written, werr = io.Copy(w, r)
		n += written
	}
	err = c.fetch(ctx, cmd, func(lit Literal, r io.Reader) (bool, error) {
		if got || !sectionIs(lit.Item, kind, spec) {
			return false, nil
		}
		// A failure of w is reported once the response has been read.
		copyTo(r)
		return true, nil
	}, func(r *Response) {
		f, ok := r.Fetch()
		if !ok || f.UID != 0 && f.UID != uid {
			return
		}
		for _, s := range f.Sections {
			if !got && s.Present() && sectionIs(s.Name, kind, spec) {
				copyTo(bytes.NewReader(s.Value.Data))
			}
		}
	})
	switch {
	case err != nil:
	case werr != nil:
		err = werr
	case !got:
		err = ErrNoContent
	}
	return n, err
}

// ReadMessage downloads the message with the unique identifier uid and parses
// it.
func (c *Client) ReadMessage(ctx context.Context, uid uint32, opts ...eml.Option) (*eml.Message, error) {
	var b bytes.Buffer
	if _, err := c.Download(ctx, uid, "", &b); err != nil {
		return nil, err
	}
	return eml.Parse(b.Bytes(), opts...)
}
