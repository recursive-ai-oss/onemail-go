package compose_test

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/tnef"
)

func addressed(names ...string) *mapi.Message {
	m := note("s")
	m.Props.Set(mapi.String(mapi.PidTagSenderSmtpAddress, "from@example.org"))
	m.Props.Set(mapi.String(mapi.PidTagSenderEmailAddress, "from@example.org"))
	m.Props.Set(mapi.String(mapi.PidTagSenderAddressType, "SMTP"))
	for _, n := range names {
		m.AddRecipient(mapi.NewRecipient(
			mapi.Int32(mapi.PidTagRecipientType, int32(mapi.RecipientTo)),
			mapi.String(mapi.PidTagDisplayName, n),
			mapi.String(mapi.PidTagAddressType, "SMTP"),
			mapi.String(mapi.PidTagEmailAddress, n+"@example.org")))
	}
	return m
}

// incomplete reports whether composing from it says the original did not read
// whole, for a reply to all, both forwards and a plain reply.
func incomplete(t *testing.T, open func() item.Item) (all, inline, attached, plain bool) {
	t.Helper()
	said := func(r *compose.Result, err error) bool {
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(r.Defects, func(d item.Defect) bool { return d.Code == compose.DefectOriginalIncomplete })
	}
	return said(compose.ReplyAll(open())), said(compose.Forward(open())),
		said(compose.Forward(open(), compose.AsAttachment())), said(compose.Reply(open()))
}

func tnefStream(t *testing.T, m *mapi.Message) []byte {
	var b bytes.Buffer
	if _, err := tnef.Write(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// recipientTable finds the attribute of the table: where it starts and the
// length of its data.
func recipientTable(t *testing.T, data []byte) (at, n int) {
	for at = 6; at+9 <= len(data); at += 9 + n + 2 {
		n = int(binary.LittleEndian.Uint32(data[at+5:]))
		if tnef.AttributeID(binary.LittleEndian.Uint32(data[at+1:])) == tnef.AttRecipTable {
			return at, n
		}
	}
	t.Fatal("no recipient table")
	return 0, 0
}

func TestRecipientsLostFromTNEF(t *testing.T) {
	whole := tnefStream(t, addressed("ann", "bob", "cat"))
	at, n := recipientTable(t, whole)
	count := func(rows uint32) []byte {
		b := bytes.Clone(whole)
		binary.LittleEndian.PutUint32(b[at+9:], rows)
		return b
	}
	row := (n - 4) / 3
	for name, c := range map[string]struct {
		data []byte
		opts []tnef.Option
		lost bool
	}{
		"whole":                    {data: whole},
		"line break after":         {data: append(bytes.Clone(whole), '\r', '\n')},
		"cut inside a row":         {data: whole[:at+9+n-5], lost: true},
		"cut between rows":         {data: whole[:at+9+4+row], lost: true},
		"cut inside the row count": {data: whole[:at+9+2], lost: true},
		"cut inside its header":    {data: whole[:at+5], lost: true},
		"more rows counted":        {data: count(4), lost: true},
		"fewer rows counted":       {data: count(2), lost: true},
		"recipient limit":          {data: whole, opts: []tnef.Option{tnef.WithLimits(tnef.Limits{MaxRecipients: 2})}, lost: true},
	} {
		all, inline, attached, plain := incomplete(t, func() item.Item {
			f, err := tnef.Parse(c.data, c.opts...)
			if err != nil {
				t.Fatal(name, err)
			}
			return f.Message()
		})
		if all != c.lost || inline != c.lost || attached != c.lost {
			t.Errorf("%s: reply all %v, forward %v, attached %v", name, all, inline, attached)
		}
		// A limit is said of any reply; otherwise a plain one has no use for
		// the recipients.
		// A cut stream has lost the sender too, so that even a plain reply
		// turns to the recipients.
		if plain && name != "recipient limit" && !strings.HasPrefix(name, "cut") {
			t.Errorf("%s: a plain reply says it", name)
		}
	}
}

func TestRecipientsLostFromMSG(t *testing.T) {
	var b bytes.Buffer
	if _, err := msg.Write(&b, addressed("ann", "bob")); err != nil {
		t.Fatal(err)
	}
	whole := b.Bytes()
	// The header of the message's property stream counts two recipients.
	header := []byte{0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0}
	at := bytes.Index(whole, header)
	if at < 0 {
		t.Fatal("no header")
	}
	counted := bytes.Clone(whole)
	counted[at+16] = 3
	// One address stream goes missing.
	var from, to []byte
	for _, u := range utf16.Encode([]rune("3003001F")) {
		from = binary.LittleEndian.AppendUint16(from, u)
	}
	for _, u := range utf16.Encode([]rune("3003002F")) {
		to = binary.LittleEndian.AppendUint16(to, u)
	}
	if !bytes.Contains(whole, from) {
		t.Fatal("no address stream")
	}
	for name, c := range map[string]struct {
		data []byte
		opts []msg.Option
		lost bool
	}{
		"whole":             {data: whole},
		"a storage missing": {data: counted, lost: true},
		"a value missing":   {data: bytes.Replace(whole, from, to, 1), lost: true},
		"recipient limit":   {data: whole, opts: []msg.Option{msg.WithLimits(msg.Limits{MaxRecipients: 1})}, lost: true},
	} {
		all, inline, attached, plain := incomplete(t, func() item.Item {
			f, err := msg.Parse(c.data, c.opts...)
			if err != nil {
				t.Fatal(name, err)
			}
			return f.Message()
		})
		if all != c.lost || inline != c.lost || attached != c.lost {
			t.Errorf("%s: reply all %v, forward %v, attached %v", name, all, inline, attached)
		}
		if plain && name != "recipient limit" {
			t.Errorf("%s: a plain reply says it", name)
		}
	}
}

func TestRecipientsLostFromMIME(t *testing.T) {
	src := []byte("From: from@example.org\r\nMessage-ID: <a@b.example>\r\nTo: ann@example.org\r\n" +
		"Cc: " + strings.Repeat("bob@example.org, ", 30) + "cat@example.org\r\n\r\ntext\r\n")
	for name, c := range map[string]struct {
		limits eml.Limits
		lost   bool
	}{
		"whole":       {},
		"field limit": {limits: eml.Limits{MaxHeaderFieldBytes: 100}, lost: true},
		"field count": {limits: eml.Limits{MaxHeadersPerEntity: 3}, lost: true},
		"block size":  {limits: eml.Limits{MaxHeaderBlockBytes: 100}, lost: true},
	} {
		all, inline, attached, plain := incomplete(t, func() item.Item {
			m, err := eml.Parse(src, eml.WithLimits(c.limits))
			if err != nil {
				t.Fatal(name, err)
			}
			return m
		})
		// Attached, the message keeps its bytes.
		if all != c.lost || inline != c.lost || attached || plain {
			t.Errorf("%s: reply all %v, forward %v, attached %v, reply %v", name, all, inline, attached, plain)
		}
	}
}
