package imap

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
)

func read(t *testing.T, input string, l Limits) ([]*Response, error) {
	t.Helper()
	r := NewReader(strings.NewReader(input), l)
	var out []*Response
	for {
		res, err := r.ReadResponse()
		if err != nil {
			return out, err
		}
		out = append(out, res)
	}
}

func TestLimits(t *testing.T) {
	for name, c := range map[string]struct {
		input string
		l     Limits
	}{
		"line":     {"* OK " + strings.Repeat("a", 100) + "\r\n", Limits{MaxLine: 50}},
		"response": {"* X {60}\r\n" + strings.Repeat("a", 60) + "\r\n", Limits{MaxResponse: 50}},
		"literal":  {"* X {99999999999999999999999}\r\n", Limits{}},
		"items":    {"* X (a b c d e)\r\n", Limits{MaxItems: 4}},
		"deep":     {"* X " + strings.Repeat("(", 2_000_000) + "\r\n", Limits{}},
	} {
		if _, err := read(t, c.input, c.l); !errors.Is(err, item.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Lists beyond the nesting limit are kept as one atom, and a literal among them
// does not put the next response out of step.
func TestDeepNesting(t *testing.T) {
	input := "* X " + strings.Repeat("(", 100_000) + "{2}\r\nab" + strings.Repeat(")", 100_000) + "\r\n* 1 EXISTS\r\n"
	got, err := read(t, input, Limits{})
	if err != io.EOF || len(got) != 2 || got[1].Name != "EXISTS" {
		t.Fatal(len(got), err)
	}
	if d := got[0].Defects; len(d) != 1 || d[0].Code != DefectNestingTooDeep {
		t.Error(d)
	}
}

// Every way a server may send a section is content; NIL is not.
func TestSectionForms(t *testing.T) {
	for input, want := range map[string]string{
		"* 1 FETCH (BODY[] {3}\r\nabc)\r\n":  "abc",
		"* 1 FETCH (BODY[] ~{3}\r\nabc)\r\n": "abc",
		"* 1 FETCH (BODY[] \"abc\")\r\n":     "abc",
		"* 1 FETCH (BODY[] abc)\r\n":         "abc",
		"* 1 FETCH (BODY[] \"\")\r\n":        "",
	} {
		got, _ := read(t, input, Limits{})
		f, ok := got[0].Fetch()
		if !ok || len(f.Sections) != 1 || !f.Sections[0].Present() || string(f.Sections[0].Value.Data) != want {
			t.Errorf("%q: %+v", input, f)
		}
	}
	got, _ := read(t, "* 1 FETCH (BODY[] NIL)\r\n", Limits{})
	if f, _ := got[0].Fetch(); f.Sections[0].Present() {
		t.Error("NIL is present")
	}
}

func TestEmbeddedSectionNumbers(t *testing.T) {
	part := `("TEXT" "PLAIN" NIL NIL NIL "7BIT" 1 1)`
	msg := `("MESSAGE" "RFC822" NIL NIL NIL "7BIT" 9 (NIL NIL NIL NIL NIL NIL NIL NIL NIL NIL) `
	got, _ := read(t, "* 1 FETCH (BODYSTRUCTURE ("+msg+part+` 1)`+msg+"("+part+part+` "MIXED") 1) "MIXED"))`+"\r\n", Limits{})
	f, _ := got[0].Fetch()
	var sections []string
	stack := []*BodyStructure{f.Structure}
	for len(stack) > 0 {
		b := stack[0]
		stack = stack[1:]
		sections = append(sections, b.Section)
		stack = append(stack, b.Parts...)
		if b.Body != nil {
			stack = append(stack, b.Body)
		}
	}
	if want := []string{"", "1", "2", "1.1", "2", "2.1", "2.2"}; !slices.Equal(sections, want) {
		t.Errorf("%q", sections)
	}
}

func TestCommandRefusesInjection(t *testing.T) {
	for name, c := range map[string]*Command{
		"name":    NewCommand("X\r\nY"),
		"atom":    NewCommand("X").Atom("a b"),
		"string":  NewCommand("X").String("a\x00"),
		"mailbox": NewCommand("X").Mailbox("a\x00"),
		"flag":    NewCommand("X").Flags("a\r\n"),
		"raw":     NewCommand("X").Raw("a\r\n"),
		"set":     NewCommand("X").Set(SeqNums(1, 0)),
		"empty":   NewCommand("X").Set(SeqSet{}),
	} {
		if _, err := c.encode("a1", encoding{}); !errors.Is(err, ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A line break in a string goes inside a literal, where it cannot end the
// command.
func TestCommandEncoding(t *testing.T) {
	c := NewCommand("X").Open().String("a b\\").Mailbox("é").Close().String("a\r\nb")
	for e, want := range map[encoding]string{
		{}:                 "t X (\"a b\\\\\" &AOk-) {4}\r\n|a\r\nb|\r\n",
		{literalMin: true}: "t X (\"a b\\\\\" &AOk-) {4+}\r\n|a\r\nb|\r\n",
		{utf8: true}:       "t X (\"a b\\\\\" \"é\") {4}\r\n|a\r\nb|\r\n",
	} {
		segs, err := encodeAll(c, "t", e)
		if err != nil || segs != want {
			t.Errorf("%+v: %q %v", e, segs, err)
		}
	}
}

func encodeAll(c *Command, tag string, e encoding) (string, error) {
	// Literal readers are consumed, so each encoding starts over.
	for _, p := range c.parts {
		if s, ok := p.r.(io.Seeker); ok {
			s.Seek(0, io.SeekStart)
		}
	}
	segs, err := c.encode(tag, e)
	var b bytes.Buffer
	for _, s := range segs {
		b.Write(s.text)
		if s.literal != nil {
			b.WriteByte('|')
			io.Copy(&b, s.literal)
			b.WriteByte('|')
		}
	}
	return b.String(), err
}

func FuzzResponse(f *testing.F) {
	for _, s := range []string{
		"* 12 FETCH (UID 4 FLAGS (\\Seen) INTERNALDATE \"17-Jul-1996 02:44:25 -0700\" BODY[HEADER.FIELDS (FROM)] {3}\r\nabc)\r\n",
		"* 1 FETCH (ENVELOPE (NIL \"s\" ((\"A\" NIL \"a\" \"h\")) NIL NIL NIL NIL NIL NIL NIL) BODYSTRUCTURE ((\"TEXT\" \"PLAIN\" NIL NIL NIL \"7BIT\" 1 1) \"MIXED\"))\r\n",
		"* OK [PERMANENTFLAGS (\\*)] x\r\nA1 NO [BADCHARSET (US-ASCII)] y\r\n+ go\r\n",
		"* LIST (\\Noselect) \"/\" \"&ZeVnLIqe-\"\r\n* STATUS x (MESSAGES 1)\r\n* SEARCH 1 2 (MODSEQ 3)\r\n",
		"* ESEARCH (TAG \"a\") UID ALL 1:3\r\n* NAMESPACE ((\"\" \"/\")) NIL NIL\r\n* VANISHED (EARLIER) 1,3:5\r\n",
		"* X ((((((\"\\\r\n* {5}\n~{0}\r\n)))[ [ {\r\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r := NewReader(bytes.NewReader(data), Limits{MaxLine: 4096, MaxResponse: 8192, MaxBufferedLiteral: 64, MaxNesting: 8, MaxItems: 512})
		for {
			res, err := r.ReadResponse()
			if err != nil {
				return
			}
			res.Capabilities()
			res.Fetch()
			res.List()
			res.MailboxStatus()
			res.Search()
			res.ESearch()
			res.Namespaces()
			res.Vanished()
		}
	})
}

func FuzzSeqSet(f *testing.F) {
	for _, s := range []string{"1", "*", "2,4:7,9,12:*", "4294967295:1", "1,,2", "0"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		s, err := ParseSeqSet(text)
		if err != nil {
			return
		}
		again, err := ParseSeqSet(s.String())
		if err != nil || again.String() != s.String() || again.Count(10) != s.Count(10) {
			t.Fatalf("%q: %q %v", text, s.String(), err)
		}
		if n := s.Numbers(10, 100); uint64(len(n)) != min(s.Count(10), 100) || !slices.IsSorted(n) {
			t.Fatalf("%q: %d numbers", text, len(n))
		}
	})
}
