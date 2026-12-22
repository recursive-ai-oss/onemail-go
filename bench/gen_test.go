package bench_test

// The inputs are generated here, deterministically, from made-up names and
// reserved example domains. No library under test takes part.

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

type person struct{ Name, Addr string }

type attach struct {
	Name, Type string
	Data       []byte
}

// spec is the content of one message, from which every format is made.
type spec struct {
	From       person
	To         []person
	Subject    string
	Date       time.Time
	ID         string
	Text, HTML string
	Latin1     bool // the text part is ISO-8859-1
	Atts       []attach
}

var (
	words  = strings.Fields("agenda budget café delivery estimate forecast garden harbour invoice journey kitchen ledger meeting naïve order parcel quarterly report schedule timetable update voucher window yearly zone")
	people = []person{
		{"José Álvarez", "jose@example.org"},
		{"Ada Byron", "ada@example.com"},
		{"Zoë Quill", "zoe.quill@example.net"},
		{"Grace Hopwood", "grace@example.org"},
		{"Bob", "bob@example.com"},
		{"Linnea Öberg", "linnea@example.net"},
	}
)

func rng(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 0x6f6e656d61696c)) }

func sentence(r *rand.Rand, n int) string {
	w := make([]string, n)
	for i := range w {
		w[i] = words[r.IntN(len(words))]
	}
	return strings.Join(w, " ")
}

func paragraphs(r *rand.Rand, size int) string {
	var b strings.Builder
	for b.Len() < size {
		for range 1 + r.IntN(4) {
			b.WriteString(sentence(r, 6+r.IntN(20)))
			b.WriteString(".\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func htmlOf(text string) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\"></head><body>\n")
	for _, p := range strings.Split(text, "\n\n") {
		b.WriteString("<p style=\"margin:0 0 1em 0\">" + p + "</p>\n")
	}
	b.WriteString("</body></html>")
	return b.String()
}

func random(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func newSpec(seed uint64, textSize int, html bool, attSizes ...int) spec {
	r := rng(seed)
	s := spec{
		From:    people[r.IntN(len(people))],
		To:      []person{people[r.IntN(len(people))], people[r.IntN(len(people))]},
		Subject: "Café " + sentence(r, 6),
		Date:    time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC).Add(time.Duration(r.IntN(200*24*3600)) * time.Second),
		ID:      fmt.Sprintf("%d.%d@example.org", seed, r.Uint32()),
		Text:    paragraphs(r, textSize),
	}
	if html {
		s.HTML = htmlOf(s.Text)
	}
	names := []string{"résumé.pdf", "figures.xlsx", "photo.jpg", "notes.bin"}
	types := []string{"application/pdf", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "image/jpeg", "application/octet-stream"}
	for i, n := range attSizes {
		s.Atts = append(s.Atts, attach{names[i%len(names)], types[i%len(types)], random(r, n)})
	}
	return s
}

func smallSpec() spec { return newSpec(1, 1800, false) }
func heavySpec() spec {
	s := newSpec(2, 3000, true, 1<<19, 1<<18, 1<<17)
	s.Latin1 = true
	return s
}

// corpusSpecs is a mailbox of mixed shapes: plain, alternative, with
// attachments, and ISO-8859-1.
func corpusSpecs(n int) []spec {
	r := rng(3)
	out := make([]spec, n)
	for i := range out {
		size := 300 + r.IntN(6000)
		switch k := i % 10; {
		case k < 4:
			out[i] = newSpec(uint64(100+i), size, false)
		case k < 7:
			out[i] = newSpec(uint64(100+i), size, true)
		case k < 9:
			out[i] = newSpec(uint64(100+i), size, true, 4096+r.IntN(60000), 2048+r.IntN(8000))
		default:
			out[i] = newSpec(uint64(100+i), size, false)
			out[i].Latin1 = true
		}
	}
	return out
}

func encodedWord(s string) string {
	for i := range len(s) {
		if s[i] >= 0x80 {
			// Words of at most 45 bytes, cut between characters.
			var out []string
			for len(s) > 0 {
				n := min(len(s), 45)
				for n < len(s) && s[n]&0xC0 == 0x80 {
					n--
				}
				out = append(out, "=?utf-8?b?"+base64.StdEncoding.EncodeToString([]byte(s[:n]))+"?=")
				s = s[n:]
			}
			return strings.Join(out, "\r\n ")
		}
	}
	return s
}

func mailbox(p person) string {
	name := encodedWord(p.Name)
	if name == p.Name {
		name = `"` + name + `"`
	}
	return name + " <" + p.Addr + ">"
}

func quotedPrintable(b *bytes.Buffer, s []byte) {
	col := 0
	put := func(t string) {
		if col+len(t) > 75 {
			b.WriteString("=\r\n")
			col = 0
		}
		b.WriteString(t)
		col += len(t)
	}
	for i, c := range s {
		switch {
		case c == '\n':
			b.WriteString("\r\n")
			col = 0
		case c == ' ' && (i+1 == len(s) || s[i+1] == '\n'), c == '=', c != ' ' && c != '\t' && (c < 33 || c > 126):
			put(fmt.Sprintf("=%02X", c))
		default:
			put(string([]byte{c}))
		}
	}
}

func base64Lines(b *bytes.Buffer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
}

func textPart(b *bytes.Buffer, subtype, text string, latin1 bool) {
	charset, data := "utf-8", []byte(text)
	if latin1 {
		charset, data = "iso-8859-1", data[:0]
		for _, c := range text {
			data = append(data, byte(c))
		}
	}
	fmt.Fprintf(b, "Content-Type: text/%s; charset=%s\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", subtype, charset)
	quotedPrintable(b, data)
	b.WriteString("\r\n")
}

// render writes the message as a mail server would have stored it, with the
// trace and signature fields real mail carries.
func render(s spec) []byte {
	var b bytes.Buffer
	for i := range 3 {
		fmt.Fprintf(&b, "Received: from relay%d.example.net (relay%d.example.net [192.0.2.%d])\r\n\tby mx.example.org with ESMTPS id %08x\r\n\tfor <%s>; %s\r\n",
			i, i, i+1, len(s.Text)*31+i, s.To[0].Addr, s.Date.Add(time.Duration(i)*time.Second).Format(time.RFC1123Z))
	}
	b.WriteString("DKIM-Signature: v=1; a=rsa-sha256; c=relaxed/relaxed; d=example.org; s=mail;\r\n\th=from:to:subject:date:message-id; bh=47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=;\r\n\tb=" + strings.Repeat("abcdEFGH", 20) + "\r\n")
	fmt.Fprintf(&b, "Date: %s\r\nFrom: %s\r\nTo: %s,\r\n %s\r\nSubject: %s\r\nMessage-ID: <%s>\r\nMIME-Version: 1.0\r\n",
		s.Date.Format(time.RFC1123Z), mailbox(s.From), mailbox(s.To[0]), mailbox(s.To[1]), encodedWord(s.Subject), s.ID)

	body := func() {
		if s.HTML == "" {
			textPart(&b, "plain", s.Text, s.Latin1)
			return
		}
		b.WriteString("Content-Type: multipart/alternative; boundary=\"alt-7d1c\"\r\n\r\n--alt-7d1c\r\n")
		textPart(&b, "plain", s.Text, s.Latin1)
		b.WriteString("--alt-7d1c\r\n")
		textPart(&b, "html", s.HTML, false)
		b.WriteString("--alt-7d1c--\r\n")
	}
	if len(s.Atts) == 0 {
		body()
		return b.Bytes()
	}
	b.WriteString("Content-Type: multipart/mixed; boundary=\"mix-93ab\"\r\n\r\n--mix-93ab\r\n")
	body()
	for _, a := range s.Atts {
		name := `filename="` + a.Name + `"`
		if encodedWord(a.Name) != a.Name {
			var p strings.Builder
			for _, c := range []byte(a.Name) {
				if c >= 0x80 || c == ' ' {
					fmt.Fprintf(&p, "%%%02X", c)
				} else {
					p.WriteByte(c)
				}
			}
			name = "filename*=utf-8''" + p.String()
		}
		fmt.Fprintf(&b, "--mix-93ab\r\nContent-Type: %s\r\nContent-Disposition: attachment; %s\r\nContent-Transfer-Encoding: base64\r\n\r\n", a.Type, name)
		base64Lines(&b, a.Data)
	}
	b.WriteString("--mix-93ab--\r\n")
	return b.Bytes()
}
