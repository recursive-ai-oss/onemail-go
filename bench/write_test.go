package bench_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/emersion/go-message/mail"
	msgauth "github.com/emersion/go-msgauth/dkim"
	"github.com/jhillyerd/enmime/v2"
	"github.com/jordan-wright/email"
	"github.com/microcosm-cc/bluemonday"
	moxdkim "github.com/mjl-/mox/dkim"
	"github.com/mjl-/mox/dns"
	moxsmtp "github.com/mjl-/mox/smtp"
	gomail "github.com/wneessen/go-mail"
	gomailv2 "gopkg.in/gomail.v2"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/dkim"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// --- Build and write a message

func draft(s spec) (*eml.Message, error) {
	d := eml.Draft{
		From: []eml.Address{{Name: s.From.Name, Addr: s.From.Addr}},
		To:   []eml.Address{{Name: s.To[0].Name, Addr: s.To[0].Addr}, {Name: s.To[1].Name, Addr: s.To[1].Addr}},
		Date: s.Date, MessageID: s.ID, Subject: s.Subject, Text: s.Text, HTML: s.HTML,
	}
	for _, a := range s.Atts {
		d.Attachments = append(d.Attachments, eml.Attachment{FileName: a.Name, ContentType: a.Type, Content: item.Bytes(a.Data)})
	}
	return d.Message()
}

func buildEML(s spec) ([]byte, error) {
	m, err := draft(s)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	_, err = m.WriteTo(&b)
	return b.Bytes(), err
}

func buildEnmime(s spec) ([]byte, error) {
	m := enmime.Builder().From(s.From.Name, s.From.Addr).To(s.To[0].Name, s.To[0].Addr).To(s.To[1].Name, s.To[1].Addr).
		Subject(s.Subject).Date(s.Date).Header("Message-ID", "<"+s.ID+">").Text([]byte(s.Text))
	if s.HTML != "" {
		m = m.HTML([]byte(s.HTML))
	}
	for _, a := range s.Atts {
		m = m.AddAttachment(a.Data, a.Type, a.Name)
	}
	p, err := m.Build()
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err = p.Encode(&b)
	return b.Bytes(), err
}

func goMailMsg(s spec) (*gomail.Msg, error) {
	m := gomail.NewMsg()
	err := errors.Join(m.FromFormat(s.From.Name, s.From.Addr), m.AddToFormat(s.To[0].Name, s.To[0].Addr), m.AddToFormat(s.To[1].Name, s.To[1].Addr))
	m.Subject(s.Subject)
	m.SetDateWithValue(s.Date)
	m.SetMessageIDWithValue(s.ID)
	m.SetBodyString(gomail.TypeTextPlain, s.Text)
	if s.HTML != "" {
		m.AddAlternativeString(gomail.TypeTextHTML, s.HTML)
	}
	for _, a := range s.Atts {
		err = errors.Join(err, m.AttachReader(a.Name, bytes.NewReader(a.Data), gomail.WithFileContentType(gomail.ContentType(a.Type))))
	}
	return m, err
}

func buildGoMail(s spec) ([]byte, error) {
	m, err := goMailMsg(s)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	_, err = m.WriteTo(&b)
	return b.Bytes(), err
}

func buildGoMessage(s spec) ([]byte, error) {
	var h mail.Header
	h.SetAddressList("From", []*mail.Address{{Name: s.From.Name, Address: s.From.Addr}})
	h.SetAddressList("To", []*mail.Address{{Name: s.To[0].Name, Address: s.To[0].Addr}, {Name: s.To[1].Name, Address: s.To[1].Addr}})
	h.SetSubject(s.Subject)
	h.SetDate(s.Date)
	h.SetMessageID(s.ID)
	var b bytes.Buffer
	w, err := mail.CreateWriter(&b, h)
	if err != nil {
		return nil, err
	}
	inline, err := w.CreateInline()
	if err != nil {
		return nil, err
	}
	put := func(wc io.WriteCloser, err error, data []byte) error {
		if err != nil {
			return err
		}
		if _, err := wc.Write(data); err != nil {
			return err
		}
		return wc.Close()
	}
	part := func(contentType, body string) error {
		var ih mail.InlineHeader
		ih.SetContentType(contentType, map[string]string{"charset": "utf-8"})
		ih.Set("Content-Transfer-Encoding", "quoted-printable")
		wc, err := inline.CreatePart(ih)
		return put(wc, err, []byte(body))
	}
	if err := part("text/plain", s.Text); err != nil {
		return nil, err
	}
	if s.HTML != "" {
		if err := part("text/html", s.HTML); err != nil {
			return nil, err
		}
	}
	if err := inline.Close(); err != nil {
		return nil, err
	}
	for _, a := range s.Atts {
		var ah mail.AttachmentHeader
		ah.SetContentType(a.Type, nil)
		ah.SetFilename(a.Name)
		ah.Set("Content-Transfer-Encoding", "base64")
		wc, err := w.CreateAttachment(ah)
		if err := put(wc, err, a.Data); err != nil {
			return nil, err
		}
	}
	err = w.Close()
	return b.Bytes(), err
}

func buildGomailV2(s spec) ([]byte, error) {
	m := gomailv2.NewMessage()
	m.SetAddressHeader("From", s.From.Addr, s.From.Name)
	m.SetHeader("To", m.FormatAddress(s.To[0].Addr, s.To[0].Name), m.FormatAddress(s.To[1].Addr, s.To[1].Name))
	m.SetHeader("Subject", s.Subject)
	m.SetDateHeader("Date", s.Date)
	m.SetHeader("Message-ID", "<"+s.ID+">")
	m.SetBody("text/plain", s.Text)
	if s.HTML != "" {
		m.AddAlternative("text/html", s.HTML)
	}
	for _, a := range s.Atts {
		m.Attach(a.Name, gomailv2.SetCopyFunc(func(w io.Writer) error {
			_, err := w.Write(a.Data)
			return err
		}), gomailv2.SetHeader(map[string][]string{"Content-Type": {a.Type}}))
	}
	var b bytes.Buffer
	_, err := m.WriteTo(&b)
	return b.Bytes(), err
}

func buildJordan(s spec) ([]byte, error) {
	e := email.NewEmail()
	address := func(p person) string { return `"` + p.Name + `" <` + p.Addr + `>` }
	e.From = address(s.From)
	e.To = []string{address(s.To[0]), address(s.To[1])}
	e.Subject = s.Subject
	e.Text = []byte(s.Text)
	if s.HTML != "" {
		e.HTML = []byte(s.HTML)
	}
	e.Headers.Set("Date", s.Date.Format(time.RFC1123Z))
	e.Headers.Set("Message-Id", "<"+s.ID+">")
	for _, a := range s.Atts {
		if _, err := e.Attach(bytes.NewReader(a.Data), a.Name, a.Type); err != nil {
			return nil, err
		}
	}
	return e.Bytes()
}

func init() {
	register("WriteMIME", func() ([]row, error) {
		var rows []row
		for _, c := range []struct {
			name string
			s    spec
		}{{"small", newSpec(1, 1800, false)}, {"attachments", newSpec(2, 3000, true, 1<<19, 1<<18, 1<<17)}} {
			want := wantMIME(c.s)
			r := row{name: c.name, bytes: int64(len(render(c.s)))}
			// The output has to read back the same in this library and in
			// another one.
			readers := []func([]byte) (mimeSum, error){
				func(b []byte) (mimeSum, error) { g, err := parseOurs(b, true); return normal(g), err },
				func(b []byte) (mimeSum, error) { g, err := parseEnmime(b, true); return normal(g), err },
			}
			for _, l := range []struct {
				name  string
				write func(spec) ([]byte, error)
			}{{ours, buildEML}, {"enmime", buildEnmime}, {"go-mail", buildGoMail}, {"go-message", buildGoMessage}, {"gomail-v2", buildGomailV2}, {"jordan-email", buildJordan}} {
				r.contenders = append(r.contenders, writer(l.name, func() ([]byte, error) { return l.write(c.s) }, want, readers...))
			}
			rows = append(rows, r)
		}
		return rows, nil
	})
}

// --- Sanitise HTML

// newsletter is an HTML body with hostile pieces among the ordinary ones, and
// the words a reader has to still see.
func newsletter(size int) (html string, keep []string) {
	r := rng(9)
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html><head><style>body{font-family:sans-serif}.x{background:url(https://tracker.example.net/bg.gif)}</style></head><body>")
	for i := 0; b.Len() < size; i++ {
		marker := fmt.Sprintf("marker%dend", i)
		keep = append(keep, marker)
		fmt.Fprintf(&b, `<table width="600" cellpadding="0"><tr><td style="padding:8px;color:#333"><h2>%s</h2><p class="x">%s %s <a href="https://www.example.org/item/%d?ref=mail">read more</a></p>`,
			sentence(r, 4), marker, sentence(r, 40), i)
		fmt.Fprintf(&b, `<img src="https://images.example.net/%d.png" width="100" alt="picture"><ul><li>%s</li><li>%s</li></ul></td></tr></table>`,
			i, sentence(r, 6), sentence(r, 6))
		switch i % 4 {
		case 0:
			b.WriteString(`<script>alert(1)</script><div onclick="steal()">x</div>`)
		case 1:
			b.WriteString(`<img src=x onerror=alert(1)><a href="javascript:alert(1)">y</a>`)
		case 2:
			b.WriteString(`<iframe src="https://evil.example.net/"></iframe><a href=" jAvAsCrIpT:alert(1)">z</a>`)
		default:
			b.WriteString(`<svg><script>alert(2)</script></svg><form action="https://evil.example.net/"><input type="submit"></form>`)
		}
	}
	b.WriteString("</body></html>")
	return b.String(), keep
}

func checkClean(out string, keep []string) error {
	lower := strings.ToLower(out)
	for _, bad := range []string{"<script", "onerror", "onclick", "javascript:", "<iframe", "alert(1)", "<form"} {
		if strings.Contains(lower, bad) {
			return fmt.Errorf("output still has %q", bad)
		}
	}
	for _, want := range keep {
		if !strings.Contains(out, want) {
			return fmt.Errorf("output lost %q", want)
		}
	}
	if !strings.Contains(out, "https://www.example.org/item/0?ref=mail") {
		return errors.New("output lost an ordinary link")
	}
	return nil
}

var sinkString string

func init() {
	register("Sanitize", func() ([]row, error) {
		var rows []row
		ugc := bluemonday.UGCPolicy()
		for _, c := range []struct {
			name string
			size int
		}{{"small", 3000}, {"newsletter", 60000}} {
			html, keep := newsletter(c.size)
			r := row{name: c.name, bytes: int64(len(html))}
			for _, l := range []struct {
				name  string
				clean func(string) string
			}{{ours, func(s string) string { return display.Sanitize(s).HTML }}, {"bluemonday", ugc.Sanitize}} {
				r.contenders = append(r.contenders, contender{
					name:  l.name,
					check: func() error { return checkClean(l.clean(html), keep) },
					run:   func() error { sinkString = l.clean(html); return nil },
				})
			}
			rows = append(rows, r)
		}
		return rows, nil
	})
}

// --- DKIM

var signed = []string{"From", "To", "Subject", "Date", "Message-ID", "MIME-Version", "Content-Type", "Content-Transfer-Encoding"}

type dkimKey struct {
	name   string
	signer crypto.Signer
	record string
}

func dkimKeys() ([]dkimKey, error) {
	// The Ed25519 key is fixed; the RSA key is new in each process, since
	// rsa.GenerateKey takes no seed.
	rsaKey, err := rsa.GenerateKey(nil, 2048)
	if err != nil {
		return nil, err
	}
	edKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	pub, err := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	if err != nil {
		return nil, err
	}
	return []dkimKey{
		{"rsa2048", rsaKey, "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(pub)},
		{"ed25519", edKey, "v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(edKey.Public().(ed25519.PublicKey))},
	}, nil
}

const dkimName = "bench._domainkey.example.org"

func signOurs(k dkimKey) (func([]byte) ([]byte, error), error) {
	s, err := dkim.NewSigner("example.org", "bench", k.signer,
		dkim.WithCanonicalization(dkim.Relaxed, dkim.Relaxed), dkim.WithHeaders(signed...))
	if err != nil {
		return nil, err
	}
	return s.Sign, nil
}

func signMsgauth(k dkimKey) (func([]byte) ([]byte, error), error) {
	o := &msgauth.SignOptions{
		Domain: "example.org", Selector: "bench", Signer: k.signer, HeaderKeys: signed,
		HeaderCanonicalization: msgauth.CanonicalizationRelaxed, BodyCanonicalization: msgauth.CanonicalizationRelaxed,
	}
	return func(msg []byte) ([]byte, error) {
		var b bytes.Buffer
		err := msgauth.Sign(&b, bytes.NewReader(msg), o)
		return b.Bytes(), err
	}, nil
}

func signMox(k dkimKey) (func([]byte) ([]byte, error), error) {
	sel := []moxdkim.Selector{{Hash: "sha256", HeaderRelaxed: true, BodyRelaxed: true, Headers: signed,
		PrivateKey: k.signer, Domain: dns.Domain{ASCII: "bench"}}}
	return func(msg []byte) ([]byte, error) {
		h, err := moxdkim.Sign(context.Background(), slog.New(slog.DiscardHandler), moxsmtp.Localpart("jose"),
			dns.Domain{ASCII: "example.org"}, sel, false, bytes.NewReader(msg))
		if err != nil {
			return nil, err
		}
		return append([]byte(h), msg...), nil
	}, nil
}

func verifyOurs(msg []byte, record string) error {
	table := dkim.NewTable()
	table.Add(dkimName, record)
	res, err := dkim.Verify(context.Background(), msg, dkim.WithResolver(table))
	if err != nil {
		return err
	}
	if len(res) != 1 || res[0].Status != dkim.StatusPass {
		return fmt.Errorf("not a pass: %+v", res)
	}
	return nil
}

func verifyMsgauth(msg []byte, record string) error {
	v, err := msgauth.VerifyWithOptions(bytes.NewReader(msg), &msgauth.VerifyOptions{
		LookupTXT: func(string) ([]string, error) { return []string{record}, nil },
	})
	if err != nil {
		return err
	}
	if len(v) != 1 {
		return fmt.Errorf("%d signatures", len(v))
	}
	return v[0].Err
}

func verifyMox(msg []byte, record string) error {
	res, err := moxdkim.Verify(context.Background(), slog.New(slog.DiscardHandler),
		dns.MockResolver{TXT: map[string][]string{dkimName + ".": {record}}}, false,
		func(*moxdkim.Sig) error { return nil }, bytes.NewReader(msg), false)
	if err != nil {
		return err
	}
	if len(res) != 1 || res[0].Status != "pass" {
		return fmt.Errorf("not a pass: %v", res)
	}
	return nil
}

func dkimMessage() []byte { return render(newSpec(10, 8000, true)) }

// unsigned removes the placeholder signature render writes.
func unsigned(msg []byte) []byte {
	a := bytes.Index(msg, []byte("DKIM-Signature:"))
	b := bytes.Index(msg, []byte("\r\nDate:"))
	return append(msg[:a:a], msg[b+2:]...)
}

func init() {
	register("DKIM", func() ([]row, error) {
		keys, err := dkimKeys()
		if err != nil {
			return nil, err
		}
		msg := unsigned(dkimMessage())
		libs := []struct {
			name   string
			sign   func(dkimKey) (func([]byte) ([]byte, error), error)
			verify func([]byte, string) error
		}{{ours, signOurs, verifyOurs}, {"go-msgauth", signMsgauth, verifyMsgauth}, {"mox", signMox, verifyMox}}
		var rows []row
		for _, k := range keys {
			sign := row{name: "sign-" + k.name, bytes: int64(len(msg))}
			verify := row{name: "verify-" + k.name, bytes: int64(len(msg))}
			ourSign, err := signOurs(k)
			if err != nil {
				return nil, err
			}
			signedMsg, err := ourSign(msg)
			if err != nil {
				return nil, err
			}
			for _, l := range libs {
				f, err := l.sign(k)
				if err != nil {
					return nil, err
				}
				sign.contenders = append(sign.contenders, contender{
					name: l.name,
					check: func() error {
						out, err := f(msg)
						if err != nil {
							return err
						}
						return errors.Join(verifyOurs(out, k.record), verifyMsgauth(out, k.record))
					},
					run: func() (err error) { sinkBytes, err = f(msg); return err },
				})
				verify.contenders = append(verify.contenders, contender{
					name: l.name,
					check: func() error {
						if err := l.verify(signedMsg, k.record); err != nil {
							return err
						}
						// A changed body must not pass.
						bad := bytes.Clone(signedMsg)
						bad[len(bad)-20] ^= 1
						if l.verify(bad, k.record) == nil {
							return errors.New("a changed message passed")
						}
						return nil
					},
					run: func() error { return l.verify(signedMsg, k.record) },
				})
			}
			rows = append(rows, sign, verify)
		}
		return rows, nil
	})
}
