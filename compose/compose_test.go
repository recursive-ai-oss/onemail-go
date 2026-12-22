package compose

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

var clock = time.Date(2024, 3, 5, 9, 0, 0, 0, time.UTC)

func parse(t testing.TB, s string) *eml.Message {
	t.Helper()
	m, err := eml.Parse([]byte(strings.ReplaceAll(s, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func wire(t testing.TB, m *eml.Message) string {
	t.Helper()
	var b bytes.Buffer
	if _, err := m.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func codes(r *Result) string {
	var s []string
	for _, d := range r.Defects {
		s = append(s, string(d.Code))
	}
	return strings.Join(s, " ")
}

const original = `From: Ann <ann@x.example>
To: me@y.example, Bob <bob@y.example>
Cc: carol@y.example
Subject: RE: Fwd: topic
Date: Mon, 4 Mar 2024 09:00:00 +0100
Message-ID: <p@x.example>
References: <r@x.example>
Content-Type: text/plain; charset=utf-8; format=flowed

a flowed 
paragraph
  stuffed
> quoted
`

func TestReplyAll(t *testing.T) {
	res, err := ReplyAll(parse(t, original), WithOwnAddresses("ME@y.example"), WithDate(clock),
		WithFrom(item.Address{Addr: "me@y.example"}), WithText(">mine"))
	if err != nil {
		t.Fatal(err)
	}
	got := wire(t, res.Message)
	want := "Date: Tue, 5 Mar 2024 09:00:00 +0000\r\nFrom: me@y.example\r\n" +
		"To: Ann <ann@x.example>, Bob <bob@y.example>\r\nCc: carol@y.example\r\n" +
		"In-Reply-To: <p@x.example>\r\nReferences: <r@x.example> <p@x.example>\r\n" +
		"Subject: Re: topic\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=us-ascii; format=flowed\r\n\r\n" +
		" >mine\r\n\r\nOn Mon, 4 Mar 2024 09:00:00 +0100, Ann <ann@x.example> wrote:\r\n" +
		">a flowed \r\n>paragraph\r\n> \x20stuffed\r\n>>quoted\r\n"
	want = strings.Replace(want, "> \x20stuffed", ">  stuffed", 1)
	if got != want || codes(res) != "" {
		t.Errorf("got %q %q\nwant %q", got, codes(res), want)
	}
}

func TestLimits(t *testing.T) {
	var to, refs strings.Builder
	for i := range 3000 {
		n := strconv.Itoa(i)
		to.WriteString("a" + n + "@x.example,\n ")
		refs.WriteString("<r" + n + "@x.example>\n ")
	}
	m := parse(t, "From: ann@x.example\nTo: "+to.String()+"z@x.example\nReferences: "+refs.String()+
		"\nMessage-ID: <p@x.example>\n\n"+strings.Repeat("line\n", 100000))
	res, err := ReplyAll(m, WithLimits(Limits{MaxQuoteCharacters: 1000}))
	if err != nil {
		t.Fatal(err)
	}
	out := wire(t, res.Message)
	if n := len(res.To) + len(res.Cc); n != 500 {
		t.Errorf("%d recipients", n)
	}
	if n := len(res.Message.References()); n != 20 {
		t.Errorf("%d references", n)
	}
	if len(out) > 20000 {
		t.Errorf("%d bytes", len(out))
	}
	if got, want := codes(res), "too-many-recipients references-truncated quote-truncated"; got != want {
		t.Errorf("defects %q, want %q", got, want)
	}
}

func TestForwardAttachedKeepsBytes(t *testing.T) {
	source := "Subject: a/b\nBroken header line\nContent-Type: multipart/mixed; boundary=b\n\n--b\n\nbare\rCR"
	m := parse(t, source)
	res, err := Forward(m, AsAttachment())
	if err != nil {
		t.Fatal(err)
	}
	out := wire(t, res.Message)
	if !strings.Contains(out, strings.ReplaceAll(source, "\n", "\r\n")) || !strings.Contains(out, "filename=a_b.eml") {
		t.Errorf("got %q", out)
	}
	if wire(t, m) != strings.ReplaceAll(source, "\n", "\r\n") {
		t.Error("the original changed")
	}
	res, err = Forward(m, AsAttachment(), WithLimits(Limits{MaxCarriedBytes: 10}))
	if err != nil || codes(res) != "attachment-skipped" {
		t.Errorf("%v %q", err, codes(res))
	}
}

// Messages that attach themselves must not multiply.
func TestForwardSelfContaining(t *testing.T) {
	m := mapi.NewMessage()
	for range 20 {
		a := mapi.NewAttachment()
		a.SetMessage(m)
		m.AddAttachment(a)
	}
	for _, opts := range [][]Option{nil, {AsAttachment()}} {
		res, err := Forward(m, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if got := codes(res); !strings.Contains(got, "attachment-skipped") || !strings.Contains(got, "parent-synthesized") {
			t.Errorf("defects %q", got)
		}
	}
}

func TestExporter(t *testing.T) {
	exported := parse(t, "Subject: exported\n\nbody\n")
	res, err := Forward(mapi.NewMessage(), AsAttachment(),
		WithExporter(func(item.Item) (*eml.Message, item.LossReport, error) {
			return exported, item.LossReport{{Name: "PidTagImportance", Kind: item.LossDropped}}, nil
		}))
	if err != nil || codes(res) != "parent-has-no-message-id" || len(res.Report) != 1 || !strings.Contains(wire(t, res.Message), "Subject: exported") {
		t.Errorf("%v", err)
	}
	failed := errors.New("no")
	_, err = Forward(mapi.NewMessage(), AsAttachment(),
		WithExporter(func(item.Item) (*eml.Message, item.LossReport, error) { return nil, nil, failed }))
	if !errors.Is(err, failed) {
		t.Errorf("%v", err)
	}
}

func TestSeededIsReproducible(t *testing.T) {
	m := parse(t, "From: a@x.example\nThread-Index: AdpuCfSzABEiM0RVZneImaq7zN3u/w==\nContent-Type: multipart/alternative; boundary=b\n\n--b\n\nt\n--b\nContent-Type: text/html\n\n<p>h</p>\n--b--\n")
	run := func() string {
		res, err := Reply(m, WithDate(clock), WithRandom(rand.NewChaCha8([32]byte{1})), WithMessageIDDomain("y.example"))
		if err != nil {
			t.Fatal(err)
		}
		return wire(t, res.Message)
	}
	if a, b := run(), run(); a != b {
		t.Errorf("%q\n%q", a, b)
	}
}

func TestConversationIndex(t *testing.T) {
	index := NewConversationIndex(clock, [16]byte{1, 2})
	for _, later := range []time.Duration{time.Hour, 3 * 365 * 24 * time.Hour} {
		out, clamped, err := AppendConversationIndex(index, clock.Add(later), 7)
		if err != nil || clamped {
			t.Fatal(err, clamped)
		}
		x, err := ParseConversationIndex(out)
		if err != nil {
			t.Fatal(err)
		}
		got := time.Duration(x.Levels[0].Elapsed()) * 100
		if diff := got - later; diff < -time.Second || diff > time.Second || x.Levels[0].Random != 7 {
			t.Errorf("elapsed %v, want %v", got, later)
		}
	}
}

func TestAuthorsHTMLIsNeverLost(t *testing.T) {
	plain := parse(t, "From: a@x.example\nMessage-ID: <p@x.example>\nContent-Type: text/plain; format=flowed\n\nquoted\n")
	for _, opts := range [][]Option{nil, {WithoutQuote()}, {AsAttachment()}} {
		for _, v := range []func(item.Item, ...Option) (*Result, error){Reply, Forward} {
			res, err := v(plain, append([]Option{WithHTML("<p>My <b>own</b> words</p>")}, opts...)...)
			if err != nil {
				t.Fatal(err)
			}
			if out := wire(t, res.Message); !strings.Contains(out, "My own words") && !strings.Contains(out, "My <b>own</b> words") {
				t.Errorf("lost: %q", out)
			}
		}
	}
}

// noBytes is a message with an attachment its source does not hold.
type noBytes struct{ *eml.Message }

func (noBytes) Attachments() ([]item.Attachment, error) {
	return []item.Attachment{{FileName: "lost.pdf", ContentType: "application/pdf", Content: item.Bytes(nil), Missing: true}}, nil
}

func TestForwardSkipsMissingAttachment(t *testing.T) {
	res, err := Forward(noBytes{parse(t, "Subject: s\n\nbody\n")})
	if err != nil {
		t.Fatal(err)
	}
	if out := wire(t, res.Message); codes(res) != "attachment-skipped" || strings.Contains(out, "lost.pdf") {
		t.Errorf("%q: %q", codes(res), out)
	}
}
