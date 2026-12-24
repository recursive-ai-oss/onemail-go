package rtf_test

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/rtf"
)

// A compressed body of a few hundred kilobytes holds millions of paragraphs;
// only so many are built.
func TestDefaultMaxNodes(t *testing.T) {
	c, err := rtf.ToHTML([]byte(`{\rtf1 ` + strings.Repeat(`a\par `, 200_000) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(c.Defects, func(d item.Defect) bool { return d.Code == rtf.DefectContentLimitExceeded }) {
		t.Errorf("no limit defect: %v", c.Defects)
	}
	if n := strings.Count(c.HTML, "<p"); n > 250_000 {
		t.Errorf("%d paragraphs", n)
	}
}
