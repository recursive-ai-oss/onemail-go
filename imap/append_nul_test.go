package imap_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/imap"
)

// RFC 9051 section 9: a literal holds no NUL; RFC 3516: a literal8 does.
func TestAppendNUL(t *testing.T) {
	ctx := context.Background()
	const data = "a\x00b"
	for _, stream := range []bool{false, true} {
		m := imap.AppendMessage{Data: []byte(data)}
		if stream {
			m = imap.AppendMessage{Reader: strings.NewReader(data), Size: 3}
		}
		c, s := connect(t, preauth, nil)
		if _, err := c.Append(ctx, "box", m); !errors.Is(err, imap.ErrArgument) {
			t.Errorf("stream %v without BINARY: %v", stream, err)
		}
		// The server is not left with a message it could take.
		c.Close()
		s.close()
		if got := s.commands(); len(got) != 0 {
			t.Errorf("stream %v: the server took %q", stream, got)
		}

		if stream {
			m.Reader = strings.NewReader(data)
		}
		c, s = connect(t, "* PREAUTH [CAPABILITY IMAP4rev1 BINARY] ready", nil)
		if _, err := c.Append(ctx, "box", m); err != nil {
			t.Fatal(err)
		}
		if got := s.commands(); !slices.ContainsFunc(got, func(l string) bool { return strings.HasSuffix(l, " box ~") }) {
			t.Errorf("stream %v with BINARY: %q", stream, got)
		}
	}
}

// A sequence set that names no message is refused before anything is sent.
func TestInvalidSetsSendNothing(t *testing.T) {
	ctx := context.Background()
	c, s := connect(t, "* PREAUTH [CAPABILITY IMAP4rev1 UIDPLUS MOVE ENABLE CONDSTORE QRESYNC] ready", nil)
	for _, bad := range []imap.SeqSet{{}, imap.SeqNums(), imap.SeqNums(0), imap.SeqNums(1, 0), imap.SeqRange(0, 4), imap.SeqFrom(0)} {
		_, store := c.Store(ctx, bad, imap.AddFlags, []string{`\Seen`})
		_, cp := c.Copy(ctx, bad, "box")
		_, move := c.Move(ctx, bad, "box")
		_, expunge := c.ExpungeUIDs(ctx, bad.UID())
		_, search := c.Search(ctx, imap.InSet(bad))
		var fetch error
		for _, err := range c.Fetch(ctx, bad) {
			fetch = err
		}
		for i, err := range []error{store, cp, move, expunge, search, fetch} {
			if !errors.Is(err, imap.ErrArgument) {
				t.Errorf("%q, command %d: %v", bad.String(), i, err)
			}
		}
	}
	if _, err := c.Select(ctx, "box", imap.QResync(1, 1, imap.SeqNums(0))); !errors.Is(err, imap.ErrArgument) {
		t.Error("QRESYNC:", err)
	}
	if got := s.commands(); len(got) != 0 {
		t.Errorf("sent %q", got)
	}
}
