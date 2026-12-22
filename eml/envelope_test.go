package eml

import "testing"

func TestObsoleteFromIsNotAnEnvelopeLine(t *testing.T) {
	for in, want := range map[string]string{
		"From : a@example.org\r\n\r\n":              "a@example.org",
		"From \t: a@example.org\r\n\r\n":            "a@example.org",
		"From a@example.org Mon Jan 1 2001\r\n\r\n": "",
	} {
		m, err := Parse([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if got := m.Root.Header.Get("From"); got != want || (m.Root.EnvelopeLine() != nil) != (want == "") {
			t.Errorf("%q: From %q, envelope %q", in, got, m.Root.EnvelopeLine())
		}
	}
}
