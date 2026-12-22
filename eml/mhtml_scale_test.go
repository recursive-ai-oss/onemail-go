package eml

import (
	"fmt"
	"strings"
	"testing"
)

// A page that uses all its parts must not search them all for each reference.
func TestResolveDoesNotScanTheResources(t *testing.T) {
	const n = 5000
	var b strings.Builder
	b.WriteString("Content-Type: multipart/related; boundary=b\r\n\r\n--b\r\nContent-Type: text/html\r\n\r\nx\r\n")
	for i := range n {
		fmt.Fprintf(&b, "--b\r\nContent-ID: <%d@a>\r\nContent-Location: http://x.test/%d\r\n\r\nx\r\n", i, i)
	}
	b.WriteString("--b--\r\n")
	m, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	page, ok := MHTMLOf(m.Root)
	if !ok {
		t.Fatal("no page")
	}
	if _, ok := page.Resolve("cid:0@A", ""); !ok {
		t.Fatal("not found")
	}
	// The names are read once, for the index: clearing them afterwards shows
	// that no later lookup goes through the resources again.
	for _, r := range page.Resources {
		r.ContentID, r.ContentLocation = "", ""
	}
	for i := range n {
		if r, ok := page.Resolve(fmt.Sprintf("http://x.test/%d", i), ""); !ok || r != page.Resources[i+1] {
			t.Fatalf("resource %d not found", i)
		}
	}
}
