package render_test

import (
	"errors"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/render"
)

// A message of a few hundred kilobytes can ask for more layout than the pages
// it may have; it is refused before the layout.
func TestTooManyElements(t *testing.T) {
	for name, raw := range map[string]string{
		"lines":    "Content-Type: text/plain\r\n\r\n" + strings.Repeat("a\r\n", 60_000),
		"elements": "Content-Type: text/html\r\n\r\n" + strings.Repeat("<br>", 60_000),
		// Each selector is tried against each element.
		"styles": "Content-Type: text/html\r\n\r\n<style>" + strings.Repeat(".c div{color:red}", 2000) + "</style>" + strings.Repeat("<div>x</div>", 6000),
	} {
		m, err := eml.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		_, err = render.PDF(io.Discard, m)
		if !errors.Is(err, render.ErrSizeLimit) || !errors.Is(err, item.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := render.PNG(m, func(render.Page) error { return nil }); !errors.Is(err, render.ErrSizeLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
