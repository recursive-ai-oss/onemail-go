package imap_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/item"
)

// A response of thirty bytes can name a million messages, and a server may send
// any number of them. Only what fits the result is expanded.
func TestRepeatedSearchSetsAreNotExpanded(t *testing.T) {
	c, _ := connect(t, "* PREAUTH [CAPABILITY IMAP4rev1 ESEARCH] ready",
		map[string]string{"UID SEARCH": strings.Repeat("* ESEARCH UID ALL 1:1000000\r\n", 500)})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := c.Search(context.Background(), imap.All(), imap.ReturnUIDs())
	runtime.ReadMemStats(&after)
	var limit *item.LimitError
	if !errors.As(err, &limit) {
		t.Fatal(err)
	}
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 100 {
		t.Errorf("allocated %d MB", mb)
	}
}
