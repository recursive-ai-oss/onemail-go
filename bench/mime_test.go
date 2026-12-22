package bench_test

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
	gomail "github.com/emersion/go-message/mail"
	"github.com/jhillyerd/enmime/v2"
	mox "github.com/mjl-/mox/message"
	"github.com/mnako/letters"
	zmessage "github.com/zostay/go-email/v2/message"
	"golang.org/x/text/encoding/charmap"
	"recursiveai.org/go/onemail"
	"recursiveai.org/go/onemail/item"
)

// mimeSum is what a program takes from a message: the envelope fields, both
// bodies as text and every attachment's decoded bytes.
type mimeSum struct {
	Subject string
	From    []person
	To      []person
	Date    int64
	Text    string
	HTML    string
	Atts    []sumAtt
}

type sumAtt struct {
	Name string
	Size int
	Data []byte // kept only when checking
}

func wantMIME(s spec) mimeSum {
	w := mimeSum{Subject: s.Subject, From: []person{s.From}, To: s.To, Date: s.Date.Unix(), Text: lfs(s.Text), HTML: lfs(s.HTML)}
	for _, a := range s.Atts {
		w.Atts = append(w.Atts, sumAtt{a.Name, len(a.Data), a.Data})
	}
	return w
}

// taker reads attachment content the way the timed loop or the check needs.
type taker bool

func (keep taker) read(name string, r io.Reader) (sumAtt, error) {
	if keep {
		data, err := io.ReadAll(r)
		return sumAtt{name, len(data), data}, err
	}
	n, err := io.Copy(io.Discard, r)
	return sumAtt{Name: name, Size: int(n)}, err
}

func (keep taker) held(name string, data []byte) sumAtt {
	if keep {
		return sumAtt{name, len(data), data}
	}
	return sumAtt{Name: name, Size: len(data)}
}

func text(b []byte) string { return string(b) }

var sink mimeSum

type parser struct {
	name  string
	parse func(data []byte, keep taker) (mimeSum, error)
}

var parsers = []parser{
	{ours, parseOurs},
	{"enmime", parseEnmime},
	{"go-message", parseGoMessage},
	{"letters", parseLetters},
	{"mox", parseMox},
	{"zostay", parseZostay},
	{"net-mail", parseStd},
}

// normal removes line-ending differences before comparing.
func normal(s mimeSum) mimeSum {
	s.Text, s.HTML = lfs(s.Text), lfs(s.HTML)
	return s
}

func init() {
	register("ParseMIME", func() ([]row, error) {
		var rows []row
		for _, c := range []struct {
			name  string
			specs []spec
		}{{"small", []spec{smallSpec()}}, {"attachments", []spec{heavySpec()}}, {"corpus", corpusSpecs(200)}} {
			var data [][]byte
			var size int64
			for _, s := range c.specs {
				d := render(s)
				data = append(data, d)
				size += int64(len(d))
			}
			r := row{name: c.name, bytes: size}
			for _, p := range parsers {
				r.contenders = append(r.contenders, contender{
					name: p.name,
					check: func() error {
						for i, d := range data {
							got, err := p.parse(d, true)
							if err != nil {
								return err
							}
							if err := same(normal(got), wantMIME(c.specs[i])); err != nil {
								return err
							}
						}
						return nil
					},
					run: func() (err error) {
						for _, d := range data {
							if sink, err = p.parse(d, false); err != nil {
								return err
							}
						}
						return nil
					},
				})
			}
			rows = append(rows, r)
		}
		return rows, nil
	})
}

func people2(list []item.Address) []person {
	out := make([]person, len(list))
	for i, a := range list {
		out[i] = person{a.Name, a.Addr}
	}
	return out
}

func itemSum(it item.Item, keep taker) (s mimeSum, err error) {
	s.Subject, _ = it.Subject()
	s.From, s.To = people2(it.From()), people2(it.To())
	if d, ok := it.Sent(); ok {
		s.Date = d.Time.Unix()
	}
	if b, err := it.TextBody(); err != nil {
		return s, err
	} else if b != nil {
		if s.Text, err = b.Text(); err != nil {
			return s, err
		}
	}
	if b, err := it.HTMLBody(); err != nil {
		return s, err
	} else if b != nil {
		if s.HTML, err = b.Text(); err != nil {
			return s, err
		}
	}
	atts, err := it.Attachments()
	if err != nil {
		return s, err
	}
	for _, a := range atts {
		r, err := a.Content.Open()
		if err != nil {
			return s, err
		}
		got, err := keep.read(a.FileName, r)
		r.Close()
		if err != nil {
			return s, err
		}
		s.Atts = append(s.Atts, got)
	}
	return s, nil
}

func parseOurs(data []byte, keep taker) (mimeSum, error) {
	it, err := onemail.Parse(data)
	if err != nil {
		return mimeSum{}, err
	}
	return itemSum(it, keep)
}

func stdPeople(list []*mail.Address) []person {
	out := make([]person, len(list))
	for i, a := range list {
		out[i] = person{a.Name, a.Address}
	}
	return out
}

func parseEnmime(data []byte, keep taker) (s mimeSum, err error) {
	env, err := enmime.ReadEnvelope(bytes.NewReader(data))
	if err != nil {
		return s, err
	}
	s.Subject = env.GetHeader("Subject")
	from, err := env.AddressList("From")
	if err != nil {
		return s, err
	}
	to, err := env.AddressList("To")
	if err != nil {
		return s, err
	}
	s.From, s.To = stdPeople(from), stdPeople(to)
	d, err := env.Date()
	if err != nil {
		return s, err
	}
	s.Date, s.Text, s.HTML = d.Unix(), env.Text, env.HTML
	for _, a := range env.Attachments {
		s.Atts = append(s.Atts, keep.held(a.FileName, a.Content))
	}
	return s, nil
}

func parseGoMessage(data []byte, keep taker) (s mimeSum, err error) {
	r, err := gomail.CreateReader(bytes.NewReader(data))
	if err != nil && !message.IsUnknownCharset(err) {
		return s, err
	}
	if s.Subject, err = r.Header.Subject(); err != nil {
		return s, err
	}
	from, err := r.Header.AddressList("From")
	if err != nil {
		return s, err
	}
	to, err := r.Header.AddressList("To")
	if err != nil {
		return s, err
	}
	for _, a := range from {
		s.From = append(s.From, person{a.Name, a.Address})
	}
	for _, a := range to {
		s.To = append(s.To, person{a.Name, a.Address})
	}
	d, err := r.Header.Date()
	if err != nil {
		return s, err
	}
	s.Date = d.Unix()
	for {
		p, err := r.NextPart()
		if errors.Is(err, io.EOF) {
			return s, nil
		} else if err != nil {
			return s, err
		}
		switch h := p.Header.(type) {
		case *gomail.InlineHeader:
			ct, _, err := h.ContentType()
			if err != nil {
				return s, err
			}
			b, err := io.ReadAll(p.Body)
			if err != nil {
				return s, err
			}
			if ct == "text/html" {
				s.HTML = text(b)
			} else {
				s.Text = text(b)
			}
		case *gomail.AttachmentHeader:
			name, err := h.Filename()
			if err != nil {
				return s, err
			}
			a, err := keep.read(name, p.Body)
			if err != nil {
				return s, err
			}
			s.Atts = append(s.Atts, a)
		}
	}
}

func parseLetters(data []byte, keep taker) (s mimeSum, err error) {
	e, err := letters.ParseEmail(bytes.NewReader(data))
	if err != nil {
		return s, err
	}
	s.Subject = e.Headers.Subject
	s.From, s.To = stdPeople(e.Headers.From), stdPeople(e.Headers.To)
	s.Date, s.Text, s.HTML = e.Headers.Date.Unix(), e.Text, e.HTML
	for _, a := range e.AttachedFiles {
		s.Atts = append(s.Atts, keep.held(a.ContentDisposition.Params["filename"], a.Data))
	}
	return s, nil
}

var quiet = slog.New(slog.DiscardHandler)

func moxPeople(list []mox.Address) []person {
	out := make([]person, len(list))
	for i, a := range list {
		out[i] = person{a.Name, a.User + "@" + a.Host}
	}
	return out
}

func parseMox(data []byte, keep taker) (s mimeSum, err error) {
	r := bytes.NewReader(data)
	root, err := mox.Parse(quiet, false, r)
	if err != nil {
		return s, err
	}
	if err := root.Walk(quiet, nil); err != nil {
		return s, err
	}
	env := root.Envelope
	if env == nil {
		return s, errors.New("no envelope")
	}
	s.Subject, s.From, s.To, s.Date = env.Subject, moxPeople(env.From), moxPeople(env.To), env.Date.Unix()
	var walk func(p *mox.Part) error
	walk = func(p *mox.Part) error {
		if p.MediaType == "MULTIPART" {
			for i := range p.Parts {
				if err := walk(&p.Parts[i]); err != nil {
					return err
				}
			}
			return nil
		}
		disposition, name, err := p.DispositionFilename()
		if err != nil {
			return err
		}
		if strings.EqualFold(disposition, "attachment") {
			a, err := keep.read(name, p.Reader())
			s.Atts = append(s.Atts, a)
			return err
		}
		b, err := io.ReadAll(p.ReaderUTF8OrBinary())
		if p.MediaSubType == "HTML" {
			s.HTML = text(b)
		} else {
			s.Text = text(b)
		}
		return err
	}
	return s, walk(&root)
}

// utf8Text converts the one other charset the inputs use, as a program over a
// library that hands back bytes has to.
func utf8Text(b []byte, contentType string) (string, string, error) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", "", err
	}
	if strings.EqualFold(params["charset"], "iso-8859-1") {
		if b, err = charmap.ISO8859_1.NewDecoder().Bytes(b); err != nil {
			return "", "", err
		}
	}
	return mt, string(b), nil
}

func parseZostay(data []byte, keep taker) (s mimeSum, err error) {
	m, err := zmessage.Parse(bytes.NewReader(data), zmessage.DecodeTransferEncoding(), zmessage.WithMaxPartLength(64<<20))
	if err != nil {
		return s, err
	}
	h := m.GetHeader()
	if s.Subject, err = h.GetSubject(); err != nil {
		return s, err
	}
	from, err := h.GetFrom()
	if err != nil {
		return s, err
	}
	to, err := h.GetTo()
	if err != nil {
		return s, err
	}
	for _, a := range from {
		s.From = append(s.From, bare(a.DisplayName(), a.Address()))
	}
	for _, a := range to {
		s.To = append(s.To, bare(a.DisplayName(), a.Address()))
	}
	d, err := h.GetDate()
	if err != nil {
		return s, err
	}
	s.Date = d.Unix()
	var walk func(p zmessage.Part) error
	walk = func(p zmessage.Part) error {
		if p.IsMultipart() {
			for _, c := range p.GetParts() {
				if err := walk(c); err != nil {
					return err
				}
			}
			return nil
		}
		h := p.GetHeader()
		if disposition, _ := h.GetPresentation(); strings.EqualFold(disposition, "attachment") {
			name, err := h.GetFilename()
			if err != nil {
				return err
			}
			a, err := keep.read(name, p.GetReader())
			s.Atts = append(s.Atts, a)
			return err
		}
		b, err := io.ReadAll(p.GetReader())
		if err != nil {
			return err
		}
		ct, err := h.Get("Content-Type")
		if err != nil {
			return err
		}
		mt, t, err := utf8Text(b, ct)
		if mt == "text/html" {
			s.HTML = t
		} else {
			s.Text = t
		}
		return err
	}
	return s, walk(m)
}

// bare drops the quotes and angle brackets a library leaves on.
func bare(name, addr string) person {
	return person{strings.Trim(name, `"`), strings.Trim(addr, "<>")}
}

var words2 = &mime.WordDecoder{CharsetReader: func(cs string, r io.Reader) (io.Reader, error) {
	return charmap.ISO8859_1.NewDecoder().Reader(r), nil
}}

func parseStd(data []byte, keep taker) (s mimeSum, err error) {
	m, err := mail.ReadMessage(bufio.NewReader(bytes.NewReader(data)))
	if err != nil {
		return s, err
	}
	if s.Subject, err = words2.DecodeHeader(m.Header.Get("Subject")); err != nil {
		return s, err
	}
	ap := mail.AddressParser{WordDecoder: words2}
	from, err := ap.ParseList(m.Header.Get("From"))
	if err != nil {
		return s, err
	}
	to, err := ap.ParseList(m.Header.Get("To"))
	if err != nil {
		return s, err
	}
	s.From, s.To = stdPeople(from), stdPeople(to)
	var d time.Time
	if d, err = m.Header.Date(); err != nil {
		return s, err
	}
	s.Date = d.Unix()
	var walk func(contentType, cte, disposition, name string, body io.Reader) error
	walk = func(contentType, cte, disposition, name string, body io.Reader) error {
		mt, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			return err
		}
		if strings.HasPrefix(mt, "multipart/") {
			mr := multipart.NewReader(body, params["boundary"])
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					return nil
				} else if err != nil {
					return err
				}
				if err := walk(p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding"),
					p.Header.Get("Content-Disposition"), p.FileName(), p); err != nil {
					return err
				}
			}
		}
		switch strings.ToLower(cte) {
		case "base64":
			body = base64.NewDecoder(base64.StdEncoding, body)
		case "quoted-printable":
			body = quotedprintable.NewReader(body)
		}
		if strings.HasPrefix(disposition, "attachment") {
			a, err := keep.read(name, body)
			s.Atts = append(s.Atts, a)
			return err
		}
		b, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		mt, t, err := utf8Text(b, contentType)
		if mt == "text/html" {
			s.HTML = t
		} else {
			s.Text = t
		}
		return err
	}
	return s, walk(m.Header.Get("Content-Type"), m.Header.Get("Content-Transfer-Encoding"), "", "", m.Body)
}
