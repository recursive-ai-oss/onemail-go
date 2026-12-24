package compose

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

func reread(t *testing.T, res *Result) *eml.Message {
	t.Helper()
	m, err := eml.Parse([]byte(wire(t, res.Message)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// odd is an original that is not a MIME message, with one hostile author.
type odd struct {
	item.Item
	from []item.Address
}

func (o odd) From() []item.Address { return o.from }

// An original whose values do not fit a header line as they stand can still be
// answered and forwarded.
func TestUnwritableSubject(t *testing.T) {
	for name, c := range map[string]struct{ field, want string }{
		"long word":   {strings.Repeat("W", 1000), strings.Repeat("W", 1000)},
		"long blanks": {"a" + strings.Repeat("\n ", 1000) + "é", "a" + strings.Repeat(" ", 1000) + "é"},
	} {
		m := parse(t, "From: a@x.example\nSubject: "+c.field+"\n\nbody\n")
		for _, opts := range [][]Option{{WithConversationIndex(IndexAlways)}, {WithConversationIndex(IndexAlways), WithUTF8Headers()}} {
			res, err := Forward(m, opts...)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			out := reread(t, res)
			subject, _ := out.Subject()
			topic, _ := out.ConversationTopic()
			if subject != "Fwd: "+c.want || topic != c.want || res.Subject != subject {
				t.Errorf("%s: subject %q, topic %q", name, subject, topic)
			}
			for _, line := range strings.Split(wire(t, res.Message), "\r\n") {
				if len(line) > 998 {
					t.Errorf("%s: a line of %d", name, len(line))
				}
			}
		}
	}
}

func TestUnwritableContentID(t *testing.T) {
	id := strings.Repeat("c", 1000)
	m := parse(t, "From: a@x.example\nContent-Type: multipart/related; boundary=b\n\n--b\nContent-Type: text/html\n\n"+
		"<img src=\"cid:"+id+"\">\n--b\nContent-Type: image/png\nContent-ID:\n <"+id+">\n\nx\n--b--\n")
	for name, make := range map[string]func() (*Result, error){
		"reply":   func() (*Result, error) { return Reply(m) },
		"forward": func() (*Result, error) { return Forward(m) },
		"rebuilt": func() (*Result, error) { return Forward(odd{m, m.From()}, AsAttachment()) },
	} {
		res, err := make()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.ContainsFunc(res.Defects, func(d item.Defect) bool { return d.Code == DefectInvalidMessageIDDropped }) {
			t.Errorf("%s: %q", name, codes(res))
		}
		// A reply carries only what its quote can show.
		if got := strings.Count(wire(t, res.Message), "Content-Type: image/png"); got != map[string]int{"reply": 0, "forward": 1, "rebuilt": 1}[name] {
			t.Errorf("%s: %d images", name, got)
		}
	}
}

func TestUnwritableFileName(t *testing.T) {
	name := strings.Repeat(`"`, 495)
	m := parse(t, "From: a@x.example\nContent-Type: multipart/mixed; boundary=b\n\n--b\n\nbody\n--b\n"+
		"Content-Disposition: attachment; filename=\""+strings.Repeat(`\"`, 495)+"\"\n\nx\n--b--\n")
	res, err := Forward(m, WithUTF8Headers())
	if err != nil {
		t.Fatal(err)
	}
	list, err := reread(t, res).Attachments()
	if err != nil || len(list) != 1 || list[0].FileName != name || codes(res) != "parent-has-no-message-id" && codes(res) != "" {
		t.Errorf("%v %d %q", err, len(list), codes(res))
	}
}

func TestUnwritableAddresses(t *testing.T) {
	// A quote in a domain literal.
	m := parse(t, "From: x@[\"]\nTo: me@y.example\nMessage-ID: <p@x.example>\n\nbody\n")
	res, err := Reply(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(codes(res), string(DefectInvalidAddressDropped)) || len(res.To) != 1 || res.To[0].Addr != "me@y.example" {
		t.Errorf("%q to %v", codes(res), res.To)
	}
	// Rebuilt messages keep names without an address, when they can be written.
	for _, from := range [][]item.Address{{{Addr: `x@["]`}}, {{Name: strings.Repeat(`"`, 497)}}} {
		res, err := Forward(odd{m, from}, AsAttachment())
		if err != nil {
			t.Fatalf("%.20v: %v", from, err)
		}
		if !strings.Contains(codes(res), string(DefectInvalidAddressDropped)) {
			t.Errorf("%.20v: %q", from, codes(res))
		}
		wire(t, res.Message)
	}
}
