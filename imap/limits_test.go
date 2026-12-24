package imap_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/item"
)

// A line or a response of exactly the limit is read, one octet more is not.
// The line end does not count.
func TestLimitsExact(t *testing.T) {
	line := "* OK " + strings.Repeat("a", 95)                // 100 octets
	literal := "* X {60}" + "\r\n" + strings.Repeat("a", 60) // 8 octets of line and 60
	for _, c := range []struct {
		input string
		lim   imap.Limits
		over  bool
	}{
		{line + "\r\n", imap.Limits{MaxLine: 100}, false},
		{line + "\n", imap.Limits{MaxLine: 100}, false},
		{line + "a\r\n", imap.Limits{MaxLine: 100}, true},
		{line + "a\n", imap.Limits{MaxLine: 100}, true},
		{literal + "\r\n", imap.Limits{MaxResponse: 68}, false},
		{literal + "\r\n", imap.Limits{MaxResponse: 67}, true},
	} {
		_, err := imap.NewReader(strings.NewReader(c.input), c.lim).ReadResponse()
		if errors.Is(err, item.ErrLimit) != c.over || !c.over && err != nil {
			t.Errorf("%q %+v: %v", c.input, c.lim, err)
		}
	}
}

// A mailbox whose name was too large to keep is reported, not left out.
func TestSkippedNameReported(t *testing.T) {
	ctx := context.Background()
	name := strings.Repeat("n", 40)
	c, _ := connect(t, preauth, map[string]string{
		"LIST":   "* LIST () \"/\" {40}\r\n" + name + "\r\n",
		"STATUS": "* STATUS {40}\r\n" + name + " (MESSAGES 1)\r\n",
		"NOOP":   "",
	}, imap.WithLimits(imap.Limits{MaxBufferedLiteral: 20}))
	_, list := c.List(ctx, "", "*")
	_, status := c.Status(ctx, "box", imap.StatusMessages)
	for _, err := range []error{list, status} {
		if !errors.Is(err, item.ErrLimit) {
			t.Error(err)
		}
	}
	if err := c.Noop(ctx); err != nil {
		t.Error("afterwards:", err)
	}
}
