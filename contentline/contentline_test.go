package contentline

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/internal/scaling"
)

func TestUnchangedWritesBack(t *testing.T) {
	for _, in := range []string{
		"", "\xef\xbb\xbfBEGIN:X\r\nEND:X", " orphan\r\n\r\nnocolon\nEND:NONE\rBEGIN:\r\r\nBEGIN:A\r\nBEGIN:B\r\nEND:A\r\n:x\r\n",
		"A;ENCODING=QUOTED-PRINTABLE:x=\r\n y\r\nP;ENCODING=b:aGVs\r\nbG8=\r\n\r\nQ:\xff\x00\r\n",
	} {
		for _, opts := range [][]Option{nil, {WithLimits(Limits{MaxLineBytes: 3, MaxDepth: 1, MaxComponents: 1, MaxProperties: 2, MaxTotalBytes: 20})}} {
			doc, err := Parse([]byte(in), opts...)
			if err != nil {
				t.Fatal(err)
			}
			if got := doc.Encode(); string(got) != in {
				t.Errorf("%q wrote back as %q", in, got)
			}
		}
	}
}

func TestEditingChangesOneLine(t *testing.T) {
	doc, _ := Parse([]byte("BEGIN:A\nX:1\nY:2"))
	a := doc.Root.Components("a")[0]
	if _, err := a.Set("x", "3"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Set("z", "4"); err != nil {
		t.Fatal(err)
	}
	if got, want := string(doc.Encode()), "BEGIN:A\nX:3\nY:2\nz:4\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := a.Property("y").SetValue("a\r\nEND:A"); err == nil {
		t.Error("a value with a line break was accepted")
	}
	if err := a.Add(a); err == nil {
		t.Error("a component was added to itself")
	}
}

func TestFoldKeepsCharactersWhole(t *testing.T) {
	p, _ := NewProperty("X", strings.Repeat("é", 100))
	doc := New()
	_ = doc.Root.Add(p)
	for _, line := range strings.Split(strings.TrimSuffix(string(doc.Encode()), "\r\n"), "\r\n") {
		if len(line) > 75 || strings.ToValidUTF8(line, "?") != line {
			t.Errorf("bad physical line %q", line)
		}
	}
	back, _ := Parse(doc.Encode())
	if got := back.Root.Property("X").Value(); got != p.Value() {
		t.Errorf("read back %q", got)
	}
}

// Each input would take quadratic time or unbounded memory if read naively.
func TestHostileInputIsLinear(t *testing.T) {
	rep := strings.Repeat
	for name, input := range map[string]func(n int) string{
		"carriage returns":  func(n int) string { return rep("A:\r", n) },
		"blank lines":       func(n int) string { return rep("\r", n) },
		"open quotes":       func(n int) string { return "X" + rep(`;a="`, n) + ":v" },
		"parameters":        func(n int) string { return "X" + rep(";a=1", n) + ":v" },
		"soft breaks":       func(n int) string { return "X;ENCODING=QUOTED-PRINTABLE:" + rep("=\r\n", n) },
		"folds":             func(n int) string { return "X" + rep("=\r\n ", n) },
		"unmatched nesting": func(n int) string { return rep("BEGIN:A\r\n", n) + rep("END:B\r\n", n) },
	} {
		scaling.Check(t, name, func(divisor int) {
			in := input(200_000 / divisor)
			doc, _ := Parse([]byte(in))
			if !bytes.Equal(doc.Encode(), []byte(in)) {
				t.Errorf("%.20q... changed", in)
			}
			doc.JSON()
		})
	}
}

func TestFormLimits(t *testing.T) {
	deep := []byte(strings.Repeat("[", 1_000_000))
	if doc, err := FromJSON(deep); err == nil || doc.Defects()[0].Code != DefectDepthLimitExceeded {
		t.Error("deep JSON", err, doc.Defects())
	}
	if doc, err := FromXML([]byte(strings.Repeat("<a>", 1_000_000))); err == nil || doc.Defects()[0].Code != DefectDepthLimitExceeded {
		t.Error("deep XML", err, doc.Defects())
	}
	wide := []byte("[" + strings.Repeat("1,", 1000) + "1]")
	if doc, _ := FromJSON(wide, WithFormLimits(FormLimits{MaxNodes: 10})); doc.Defects()[0].Code != DefectNodeLimitExceeded {
		t.Error("wide JSON", doc.Defects())
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("BEGIN:VCARD\r\nVERSION:2.1\r\ng.N;CHARSET=latin1;ENCODING=QUOTED-PRINTABLE:a=\r\nb;c\r\nP;BASE64:aGk=\r\nEND:VCARD\r\n"))
	f.Add([]byte("BEGIN:VCALENDAR\nBEGIN:VEVENT\nATTENDEE;CN=\"a^'b\":mailto:a@b\nRRULE:FREQ=DAILY\nEND:VCALENDAR\n x"))
	f.Fuzz(func(t *testing.T, data []byte) {
		for range NewReader(data).Lines() {
		}
		doc, _ := Parse(data)
		if got := doc.Encode(); !bytes.Equal(got, data) {
			t.Fatalf("wrote %q", got)
		}
		doc.JSON()
		doc.XCal()
		doc.XCard()
	})
}

func FuzzFromJSON(f *testing.F) {
	f.Add([]byte(`["vcalendar",[],[["vevent",[["rrule",{},"recur",{"freq":"DAILY","until":"2026-01-01"}],["geo",{},"float",[1,2]]],[]]]]`))
	f.Add([]byte(`["vcard",[["version",{},"text","2.1"],["n",{"group":"g"},"text",["a",["b","c"]]],["x",{},"period",["a","PT1H"]]]]/*c*/`))
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, _ := FromJSON(data)
		checkWritten(t, doc)
	})
}

func FuzzFromXML(f *testing.F) {
	f.Add([]byte(`<icalendar xmlns="urn:ietf:params:xml:ns:icalendar-2.0"><vcalendar><properties><rrule><recur><freq>DAILY</freq></recur></rrule></properties></vcalendar></icalendar>`))
	f.Add([]byte(`<vcards xmlns="urn:ietf:params:xml:ns:vcard-4.0"><vcard><group name="g"><n><surname>a</surname></n></group><a xmlns="x"/></vcard></vcards>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, _ := FromXML(data)
		checkWritten(t, doc)
	})
}

// checkWritten requires that what a form produced reads back as the same lines.
func checkWritten(t *testing.T, doc *Document) {
	t.Helper()
	first := doc.Encode()
	back, _ := Parse(first)
	if got := back.Encode(); !bytes.Equal(got, first) {
		t.Fatalf("%q read back as %q", first, got)
	}
	if a, b := count(doc.Root), count(back.Root); a != b {
		t.Fatalf("%d items written, %d read: %q", a, b, first)
	}
	doc.JSON()
	doc.XCal()
	doc.XCard()
}

func count(c *Component) int {
	n := 0
	for _, it := range c.Nodes() {
		n++
		if x, ok := it.(*Component); ok {
			n += count(x)
		}
	}
	return n
}

func FuzzParseRule(f *testing.F) {
	f.Add("FREQ=YEARLY;BYDAY=-1SU,+2MO;BYMONTH=1;UNTIL=20260101T000000Z;WKST=SU;X=1")
	f.Fuzz(func(t *testing.T, s string) {
		r, ok := ParseRule(s, "")
		if !ok {
			return
		}
		again, ok := ParseRule(r.String(), "")
		if !ok || again.String() != r.String() {
			t.Fatalf("%q became %q", s, r.String())
		}
	})
}

func TestFormDefects(t *testing.T) {
	const ns = `<icalendar xmlns="urn:ietf:params:xml:ns:icalendar-2.0" xmlns:o="urn:other"><vcalendar><components><vevent><properties>`
	const end = `</properties></vevent></components></vcalendar></icalendar>`
	for _, c := range []struct {
		form, input, want string
	}{
		{"xml", ns + `<summary><text>s</text><o:y/></summary>` + end, "foreign-content"},
		{"xml", ns + `<summary o:a="1"><text>s</text></summary>` + end, "foreign-content"},
		{"xml", ns + `<x-a><integer>1</integer><text>b</text></x-a>` + end, "mixed-value-types"},
		{"xml", ns + `<summary xml:lang="en"><text>s</text></summary>` + end, ""},
		{"json", `["vevent", [["dtstart", {}, "date-time", 5]], []]`, "value-shape"},
		{"json", `["vevent", [["priority", {}, "integer", "5"]], []]`, "value-shape"},
		{"json", `["vevent", [["x-a", {}, "unknown", "a\nb"]], []]`, "line-break-escaped"},
		{"json", `["vevent", [["summary", {}, "text", "a\nb"], ["geo", {}, "float", [1.5, -2]]], []]`, ""},
	} {
		read := FromJSON
		if c.form == "xml" {
			read = FromXML
		}
		d, err := read([]byte(c.input))
		var got []string
		for _, x := range d.Defects() {
			got = append(got, string(x.Code))
		}
		if err != nil || strings.Join(got, " ") != c.want {
			t.Errorf("%s: %v, %v, want %q", c.input, got, err, c.want)
		}
	}
}

func TestNarrowFoldWidth(t *testing.T) {
	d := New()
	p, _ := NewProperty("X", "abcdef\u00e9")
	if err := d.Root.AddProperty(p); err != nil {
		t.Fatal(err)
	}
	for width, want := range map[int]string{
		5: "X:abc\r\n def\r\n \u00e9\r\n",
		1: "X:\r\n a\r\n b\r\n c\r\n d\r\n e\r\n f\r\n \u00e9\r\n",
	} {
		if got := string(d.Encode(WithFoldWidth(width))); got != want {
			t.Errorf("width %d: %q", width, got)
		}
	}
}
