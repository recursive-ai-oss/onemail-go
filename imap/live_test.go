package imap_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/internal/livetest"
)

// The tests here run against a real server; package livetest describes the
// variables that name it.

var liveModes = []struct {
	name, env string
	option    imap.Option
}{{"starttls", "IMAP", imap.WithStartTLS(imap.StartTLSRequired)}, {"implicit-tls", "IMAPS", imap.WithImplicitTLS()}}

func liveDial(t *testing.T, env string, mode imap.Option, opts ...imap.Option) *imap.Client {
	t.Helper()
	address, dial := livetest.Server(t, env)
	c, err := imap.Dial(livetest.Context(t), address, append([]imap.Option{mode, imap.WithDialer(dial), imap.WithTLSConfig(livetest.TLS(t))}, opts...)...)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestLiveRefusesPlaintext(t *testing.T) {
	var sent bytes.Buffer
	c := liveDial(t, "IMAP", imap.WithStartTLS(imap.StartTLSDisabled), imap.WithTrace(func(out bool, data []byte) {
		if out {
			sent.Write(data)
		}
	}))
	ctx := livetest.Context(t)
	if err := c.Login(ctx, livetest.User(), livetest.Password()); !errors.Is(err, imap.ErrInsecureAuth) {
		t.Errorf("err = %v", err)
	}
	if s := sent.String(); strings.Contains(s, "LOGIN") || strings.Contains(s, "AUTHENTICATE") {
		t.Errorf("sent %q", s)
	}
}

func TestLiveMechanisms(t *testing.T) {
	for _, mode := range liveModes {
		t.Run(mode.name, func(t *testing.T) {
			for _, name := range livetest.Mechanisms {
				t.Run(name, func(t *testing.T) {
					c := liveDial(t, mode.env, mode.option)
					address, _ := livetest.Server(t, mode.env)
					state, ok := c.Conn().TLSState()
					if !ok {
						t.Fatal("not encrypted")
					}
					ctx := livetest.Context(t)
					m := livetest.Mechanism(t, name, c.Mechanisms(), state, address)
					if err := c.Authenticate(ctx, m); err != nil {
						livetest.Refused(t, err)
					}
					if _, err := c.Select(ctx, "INBOX"); err != nil {
						t.Errorf("after auth: %v", err)
					}
				})
			}
			t.Run("LOGIN-command", func(t *testing.T) {
				c := liveDial(t, mode.env, mode.option)
				ctx := livetest.Context(t)
				if err := c.Login(ctx, livetest.User(), livetest.Password()); err != nil {
					t.Fatalf("login: %v", err)
				}
				if _, err := c.Select(ctx, "INBOX"); err != nil {
					t.Errorf("after login: %v", err)
				}
			})
		})
	}
}

// login dials and signs in.
func login(t *testing.T, env string, mode imap.Option, opts ...imap.Option) *imap.Client {
	t.Helper()
	c := liveDial(t, env, mode, opts...)
	if err := c.Login(livetest.Context(t), livetest.User(), livetest.Password()); err != nil {
		t.Fatalf("login: %v", err)
	}
	return c
}

// mailbox creates a mailbox of its own for a test.
func mailbox(t *testing.T, c *imap.Client) string {
	t.Helper()
	name := livetest.ID()
	ctx := livetest.Context(t)
	if err := c.Create(ctx, name); err != nil {
		t.Fatalf("create: %v", err)
	}
	return name
}

func appendOne(t *testing.T, c *imap.Client, box string, data []byte) uint32 {
	t.Helper()
	r, err := c.Append(livetest.Context(t), box, imap.AppendMessage{Data: data, Flags: []string{`\Seen`}, Date: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if len(r.UIDs) == 1 {
		return r.UIDs[0]
	}
	return 0
}

func fetch(t *testing.T, c *imap.Client, set imap.SeqSet, opts ...imap.FetchOption) []*imap.Message {
	t.Helper()
	var out []*imap.Message
	for m, err := range c.Fetch(livetest.Context(t), set, opts...) {
		if err != nil {
			t.Fatalf("fetch: %v", err)
		}
		out = append(out, m)
	}
	return out
}

func offered(t *testing.T, c *imap.Client, capability string) {
	t.Helper()
	if !c.HasCapability(capability) {
		t.Skipf("not offered: %s", capability)
	}
}

func TestLiveMail(t *testing.T) {
	for _, mode := range liveModes {
		t.Run(mode.name, func(t *testing.T) { liveMail(t, mode.env, mode.option) })
	}
}

func liveMail(t *testing.T, env string, mode imap.Option) {
	livetest.Server(t, env)
	// selected returns a session with a new mailbox holding one message.
	selected := func(t *testing.T, opts []imap.Option, sel ...imap.SelectOption) (*imap.Client, string, []byte, uint32) {
		c := login(t, env, mode, opts...)
		box := mailbox(t, c)
		data := livetest.Message(livetest.ID())
		uid := appendOne(t, c, box, data)
		m, err := c.Select(livetest.Context(t), box, sel...)
		if err != nil {
			t.Fatalf("select: %v", err)
		}
		if m.Exists != 1 || m.UIDValidity == 0 {
			t.Fatalf("selected: %+v", m)
		}
		if uid == 0 {
			uid = fetch(t, c, imap.SeqNums(1), imap.FetchUID())[0].UID
		}
		return c, box, data, uid
	}

	t.Run("LIST-and-STATUS", func(t *testing.T) {
		c, box, _, _ := selected(t, nil)
		ctx := livetest.Context(t)
		all, err := c.List(ctx, "", "*")
		if err != nil || !slices.ContainsFunc(all, func(m imap.MailboxInfo) bool { return m.Name == box }) {
			t.Fatalf("list: %+v %v", all, err)
		}
		status, err := c.Status(ctx, box, "MESSAGES", "UIDNEXT")
		if err != nil || status["MESSAGES"] != 1 {
			t.Errorf("status: %v %v", status, err)
		}
		renamed := box + "-renamed"
		other := mailbox(t, c)
		if err := c.Rename(ctx, other, renamed); err != nil {
			t.Errorf("rename: %v", err)
		}
		if err := c.Subscribe(ctx, renamed); err != nil {
			t.Errorf("subscribe: %v", err)
		}
		if err := c.Unsubscribe(ctx, renamed); err != nil {
			t.Errorf("unsubscribe: %v", err)
		}
		if err := c.Delete(ctx, renamed); err != nil {
			t.Errorf("delete: %v", err)
		}
	})
	t.Run("modified-UTF-7-names", func(t *testing.T) {
		c := login(t, env, mode)
		ctx := livetest.Context(t)
		name := livetest.ID() + " Entw\u00fcrfe & \u53f0\u5317"
		if err := c.Create(ctx, name); err != nil {
			t.Fatalf("create: %v", err)
		}
		all, err := c.List(ctx, "", "*")
		if err != nil || !slices.ContainsFunc(all, func(m imap.MailboxInfo) bool { return m.Name == name }) {
			t.Errorf("list: %+v %v", all, err)
		}
		if _, err := c.Select(ctx, name); err != nil {
			t.Errorf("select: %v", err)
		}
	})
	t.Run("APPEND-and-FETCH-whole", func(t *testing.T) {
		c, _, data, uid := selected(t, nil)
		got := fetch(t, c, imap.UIDs(uid), imap.FetchSource(), imap.FetchFlags(), imap.FetchInternalDate(), imap.FetchSize(), imap.FetchEnvelope(), imap.FetchStructure(), imap.FetchHeader())
		if len(got) != 1 {
			t.Fatalf("got %d", len(got))
		}
		m := got[0]
		source, _ := m.Source()
		if !bytes.Equal(source, data) {
			livetest.SameMessage(t, source, data)
			t.Error("the source is not what was appended")
		}
		if m.Size != int64(len(data)) || !slices.Contains(m.Flags, `\Seen`) || m.InternalDate.Unix() != time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC).Unix() {
			t.Errorf("size %d flags %v date %v", m.Size, m.Flags, m.InternalDate)
		}
		if m.Envelope == nil || m.Structure == nil || len(m.Defects) != 0 {
			t.Errorf("envelope %v structure %v defects %v", m.Envelope, m.Structure, m.Defects)
		}
		parsed, err := c.ReadMessage(livetest.Context(t), uid)
		if err != nil || len(parsed.From()) != 1 {
			t.Errorf("ReadMessage: %v", err)
		}
	})
	t.Run("MULTIAPPEND-or-one-by-one", func(t *testing.T) {
		c := login(t, env, mode)
		ctx := livetest.Context(t)
		box := mailbox(t, c)
		one, two := livetest.Message(livetest.ID()), livetest.Message(livetest.ID())
		if _, err := c.Append(ctx, box, imap.AppendMessage{Data: one}, imap.AppendMessage{Reader: bytes.NewReader(two), Size: int64(len(two))}); err != nil {
			t.Fatalf("append: %v", err)
		}
		m, err := c.Select(ctx, box)
		if err != nil || m.Exists != 2 {
			t.Fatalf("select: %+v %v", m, err)
		}
	})
	t.Run("FETCH-partial", func(t *testing.T) {
		c, _, data, uid := selected(t, nil)
		ctx := livetest.Context(t)
		var part bytes.Buffer
		if _, err := c.Download(ctx, uid, "", &part, imap.Range(10, 100)); err != nil || !bytes.Equal(part.Bytes(), data[10:110]) {
			t.Errorf("range: %q %v", part.String(), err)
		}
		var text bytes.Buffer
		body := data[bytes.Index(data, []byte("\r\n\r\n"))+4:]
		if _, err := c.Download(ctx, uid, "1", &text); err != nil || !bytes.Equal(text.Bytes(), body) {
			t.Errorf("part 1: %d bytes, want %d, %v", text.Len(), len(body), err)
		}
		m := fetch(t, c, imap.UIDs(uid), imap.FetchHeaderFields("Subject"))
		if len(m) != 1 || len(m[0].Sections) == 0 {
			t.Errorf("header fields: %+v", m)
		}
	})
	t.Run("FETCH-BINARY", func(t *testing.T) {
		c, _, data, uid := selected(t, nil)
		offered(t, c, "BINARY")
		var text bytes.Buffer
		body := data[bytes.Index(data, []byte("\r\n\r\n"))+4:]
		if _, err := c.Download(livetest.Context(t), uid, "1", &text, imap.Decoded()); err != nil || !bytes.Equal(text.Bytes(), body) {
			t.Errorf("binary: %d bytes, want %d, %v", text.Len(), len(body), err)
		}
	})
	t.Run("SEARCH", func(t *testing.T) {
		c, _, data, uid := selected(t, nil)
		ctx := livetest.Context(t)
		subject := string(data[bytes.Index(data, []byte("Subject: "))+9:][:20])
		for name, criteria := range map[string]imap.Criteria{
			"subject":    imap.Subject(subject),
			"and-or-not": imap.And(imap.Seen(), imap.Or(imap.Subject("nothing-like-it"), imap.From(livetest.User())), imap.Not(imap.Deleted())),
			"dates":      imap.And(imap.Since(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)), imap.Before(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))),
			"8-bit":      imap.Body("Gr\u00fc\u00dfe"),
		} {
			var found *imap.SearchResult
			var err error
			if !livetest.Eventually(func() bool {
				found, err = c.Search(ctx, criteria, imap.ReturnUIDs())
				return err != nil || slices.Equal(found.Numbers, []uint32{uid})
			}) || err != nil {
				t.Errorf("%s: %+v %v", name, found, err)
			}
		}
		found, err := c.Search(ctx, imap.Subject("nothing-like-it"))
		if err != nil || len(found.Numbers) != 0 {
			t.Errorf("no match: %+v %v", found, err)
		}
	})
	t.Run("ESEARCH", func(t *testing.T) {
		c, _, _, uid := selected(t, nil)
		offered(t, c, "ESEARCH")
		found, err := c.Search(livetest.Context(t), imap.All(), imap.ReturnUIDs(), imap.ReturnCount(), imap.ReturnMin(), imap.ReturnMax(), imap.ReturnAll())
		if err != nil || !slices.Equal(found.Numbers, []uint32{uid}) {
			t.Errorf("%+v %v", found, err)
		}
	})
	t.Run("SORT", func(t *testing.T) {
		c, _, _, uid := selected(t, nil)
		offered(t, c, "SORT")
		got, err := c.Sort(livetest.Context(t), []imap.SortKey{{Key: "SUBJECT", Reverse: true}}, imap.All(), imap.ReturnUIDs())
		if err != nil || !slices.Equal(got, []uint32{uid}) {
			t.Errorf("%v %v", got, err)
		}
	})
	t.Run("THREAD", func(t *testing.T) {
		c, _, _, _ := selected(t, nil)
		offered(t, c, "THREAD=REFERENCES")
		got, err := c.Thread(livetest.Context(t), "REFERENCES", imap.All())
		if err != nil || len(got) != 1 {
			t.Errorf("%v %v", got, err)
		}
	})
	t.Run("STORE", func(t *testing.T) {
		c, _, _, uid := selected(t, nil)
		ctx := livetest.Context(t)
		for _, step := range []struct {
			mode  imap.StoreMode
			flags []string
			want  bool
		}{{imap.AddFlags, []string{`\Flagged`, "$Label1"}, true}, {imap.RemoveFlags, []string{`\Flagged`}, false}, {imap.SetFlags, []string{`\Flagged`}, true}} {
			if _, err := c.Store(ctx, imap.UIDs(uid), step.mode, step.flags); err != nil {
				t.Fatalf("store: %v", err)
			}
			m := fetch(t, c, imap.UIDs(uid), imap.FetchFlags())
			if len(m) != 1 || slices.Contains(m[0].Flags, `\Flagged`) != step.want {
				t.Errorf("after %v %v: %v", step.mode, step.flags, m[0].Flags)
			}
		}
	})
	t.Run("COPY", func(t *testing.T) {
		c, _, data, uid := selected(t, nil)
		ctx := livetest.Context(t)
		to := mailbox(t, c)
		r, err := c.Copy(ctx, imap.UIDs(uid), to)
		if err != nil || c.HasCapability("UIDPLUS") && r.UIDValidity == 0 {
			t.Fatalf("copy: %+v %v", r, err)
		}
		if _, err := c.Select(ctx, to); err != nil {
			t.Fatalf("select: %v", err)
		}
		source, _ := fetch(t, c, imap.SeqNums(1), imap.FetchSource())[0].Source()
		if !bytes.Equal(source, data) {
			t.Error("the copy differs")
		}
	})
	t.Run("MOVE", func(t *testing.T) {
		c, from, _, uid := selected(t, nil)
		ctx := livetest.Context(t)
		to := mailbox(t, c)
		if _, err := c.Move(ctx, imap.UIDs(uid), to); err != nil {
			t.Fatalf("move: %v", err)
		}
		for box, want := range map[string]uint64{from: 0, to: 1} {
			if status, err := c.Status(ctx, box, "MESSAGES"); err != nil || status["MESSAGES"] != want {
				t.Errorf("%s: %v %v", box, status, err)
			}
		}
	})
	t.Run("EXPUNGE", func(t *testing.T) {
		c, box, _, uid := selected(t, nil)
		ctx := livetest.Context(t)
		if _, err := c.Store(ctx, imap.UIDs(uid), imap.AddFlags, []string{`\Deleted`}); err != nil {
			t.Fatalf("store: %v", err)
		}
		if _, err := c.ExpungeUIDs(ctx, imap.UIDs(uid)); err != nil {
			t.Fatalf("expunge: %v", err)
		}
		if m, err := c.Select(ctx, box); err != nil || m.Exists != 0 {
			t.Errorf("%+v %v", m, err)
		}
		if err := c.Unselect(ctx); err != nil && c.HasCapability("UNSELECT") {
			t.Errorf("unselect: %v", err)
		}
	})
	idle := func(t *testing.T, opts []imap.Option) {
		c, box, _, _ := selected(t, opts)
		offered(t, c, "IDLE")
		other := login(t, env, mode)
		ctx := livetest.Context(t)
		done := make(chan error, 1)
		go func() {
			time.Sleep(300 * time.Millisecond)
			_, err := other.Append(ctx, box, imap.AppendMessage{Data: livetest.Message(livetest.ID())})
			done <- err
		}()
		seen := false
		for e, err := range c.Idle(ctx) {
			if err != nil {
				t.Fatalf("idle: %v", err)
			}
			if e.Kind == imap.EventExists && e.Count == 2 {
				seen = true
				break
			}
		}
		if err := <-done; err != nil {
			t.Fatalf("append: %v", err)
		}
		if !seen {
			t.Error("no event for the new message")
		}
		if err := c.Noop(ctx); err != nil {
			t.Errorf("after IDLE: %v", err)
		}
	}
	t.Run("IDLE", func(t *testing.T) { idle(t, nil) })
	t.Run("IDLE-renewed", func(t *testing.T) {
		c, _, _, _ := selected(t, nil)
		offered(t, c, "IDLE")
		ctx := livetest.Context(t)
		short, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		for _, err := range c.Idle(short, imap.IdleRenewal(200*time.Millisecond)) {
			if err != nil {
				t.Fatalf("idle: %v", err)
			}
		}
		if err := c.Noop(ctx); err != nil {
			t.Errorf("after IDLE: %v", err)
		}
	})
	t.Run("CONDSTORE", func(t *testing.T) {
		c := login(t, env, mode)
		offered(t, c, "CONDSTORE")
		ctx := livetest.Context(t)
		c, _, _, uid := selected(t, nil, imap.CondStore())
		before := fetch(t, c, imap.UIDs(uid), imap.FetchModSeq())[0].ModSeq
		if before == 0 {
			t.Fatal("no MODSEQ")
		}
		if _, err := c.Store(ctx, imap.UIDs(uid), imap.AddFlags, []string{`\Flagged`}, imap.UnchangedSince(before)); err != nil {
			t.Fatalf("store: %v", err)
		}
		if got := fetch(t, c, imap.UIDs(uid), imap.FetchFlags(), imap.ChangedSince(before)); len(got) != 1 || got[0].ModSeq <= before {
			t.Errorf("changed since: %+v", got)
		}
		// A change made against an old value is refused for that message.
		modified, err := c.Store(ctx, imap.UIDs(uid), imap.AddFlags, []string{`\Answered`}, imap.UnchangedSince(before))
		if flags := fetch(t, c, imap.UIDs(uid), imap.FetchFlags())[0].Flags; slices.Contains(flags, `\Answered`) || modified.IsEmpty() {
			t.Errorf("conditional store: %v %v, flags %v", modified, err, flags)
		}
		found, err := c.Search(ctx, imap.ModSeq(before+1), imap.ReturnUIDs())
		if err != nil || !slices.Equal(found.Numbers, []uint32{uid}) || found.ModSeq == 0 {
			t.Errorf("search: %+v %v", found, err)
		}
	})
	t.Run("QRESYNC", func(t *testing.T) {
		c := login(t, env, mode)
		offered(t, c, "QRESYNC")
		ctx := livetest.Context(t)
		c, box, _, uid := selected(t, nil, imap.CondStore())
		second := appendOne(t, c, box, livetest.Message(livetest.ID()))
		m, err := c.Select(ctx, box, imap.CondStore())
		if err != nil {
			t.Fatalf("select: %v", err)
		}
		other := login(t, env, mode)
		if _, err := other.Select(ctx, box); err != nil {
			t.Fatalf("select: %v", err)
		}
		if _, err := other.Store(ctx, imap.UIDs(uid), imap.AddFlags, []string{`\Deleted`}); err != nil {
			t.Fatalf("store: %v", err)
		}
		if _, err := other.ExpungeUIDs(ctx, imap.UIDs(uid)); err != nil {
			t.Fatalf("expunge: %v", err)
		}
		if second != 0 {
			if _, err := other.Store(ctx, imap.UIDs(second), imap.AddFlags, []string{`\Flagged`}); err != nil {
				t.Fatalf("store: %v", err)
			}
		}
		again := login(t, env, mode)
		now, err := again.Select(ctx, box, imap.QResync(m.UIDValidity, m.HighestModSeq, imap.UIDs(uid, second)))
		if err != nil {
			t.Fatalf("resync: %v", err)
		}
		var vanished, changed bool
		for _, e := range now.Resync {
			vanished = vanished || e.Kind == imap.EventVanished && e.Earlier
			changed = changed || e.Fetch != nil && e.Fetch.UID == second
		}
		if !vanished || !changed {
			t.Errorf("resync: %+v", now.Resync)
		}
	})
	t.Run("COMPRESS", func(t *testing.T) {
		probe := login(t, env, mode)
		offered(t, probe, "COMPRESS=DEFLATE")
		c, box, data, uid := selected(t, []imap.Option{imap.WithCompression()})
		if source, _ := fetch(t, c, imap.UIDs(uid), imap.FetchSource())[0].Source(); !bytes.Equal(source, data) {
			t.Error("the source differs")
		}
		large := append(livetest.Message(livetest.ID()), bytes.Repeat([]byte("0123456789 abcdefghij\r\n"), 100_000)...)
		second := appendOne(t, c, box, large)
		if second != 0 {
			var out bytes.Buffer
			if _, err := c.Download(livetest.Context(t), second, "", &out); err != nil || !bytes.Equal(out.Bytes(), large) {
				t.Errorf("large: %d of %d, %v", out.Len(), len(large), err)
			}
		}
		if err := c.Logout(livetest.Context(t)); err != nil {
			t.Errorf("logout: %v", err)
		}
	})
	t.Run("COMPRESS-then-IDLE", func(t *testing.T) {
		probe := login(t, env, mode)
		offered(t, probe, "COMPRESS=DEFLATE")
		idle(t, []imap.Option{imap.WithCompression()})
	})
	t.Run("UTF8=ACCEPT", func(t *testing.T) {
		c := login(t, env, mode, imap.WithUTF8())
		offered(t, c, "UTF8=ACCEPT")
		ctx := livetest.Context(t)
		if !slices.ContainsFunc(c.Enabled(), func(s string) bool { return strings.EqualFold(s, "UTF8=ACCEPT") || strings.EqualFold(s, "IMAP4rev2") }) {
			t.Fatalf("enabled: %v", c.Enabled())
		}
		name := livetest.ID() + " Entw\u00fcrfe \u53f0\u5317"
		if err := c.Create(ctx, name); err != nil {
			t.Fatalf("create: %v", err)
		}
		data := bytes.Replace(livetest.Message(livetest.ID()), []byte("Subject: "), []byte("Subject: Gr\u00fc\u00dfe "), 1)
		uid := appendOne(t, c, name, data)
		if _, err := c.Select(ctx, name); err != nil {
			t.Fatalf("select: %v", err)
		}
		if uid == 0 {
			uid = fetch(t, c, imap.SeqNums(1), imap.FetchUID())[0].UID
		}
		m := fetch(t, c, imap.UIDs(uid), imap.FetchSource(), imap.FetchEnvelope())[0]
		if source, _ := m.Source(); !bytes.Equal(source, data) {
			t.Error("the source differs")
		}
		if m.Envelope == nil || !strings.HasPrefix(m.Envelope.Subject, "Gr\u00fc\u00dfe ") {
			t.Errorf("envelope: %+v", m.Envelope)
		}
		var found *imap.SearchResult
		var err error
		if !livetest.Eventually(func() bool {
			found, err = c.Search(ctx, imap.Body("Gr\u00fc\u00dfe"), imap.ReturnUIDs())
			return err != nil || slices.Equal(found.Numbers, []uint32{uid})
		}) || err != nil {
			t.Errorf("search: %+v %v", found, err)
		}
	})
	t.Run("SPECIAL-USE", func(t *testing.T) {
		c := login(t, env, mode)
		offered(t, c, "SPECIAL-USE")
		all, err := c.List(livetest.Context(t), "", "*")
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if !slices.ContainsFunc(all, func(m imap.MailboxInfo) bool { return m.SpecialUse != "" }) {
			t.Skipf("not offered: no mailbox has a use: %+v", all)
		}
	})
	t.Run("LIST-STATUS", func(t *testing.T) {
		c := login(t, env, mode)
		offered(t, c, "LIST-STATUS")
		all, err := c.List(livetest.Context(t), "", "*", imap.ListStatus("MESSAGES"), imap.ListChildren())
		if err != nil || len(all) == 0 || !slices.ContainsFunc(all, func(m imap.MailboxInfo) bool { return m.Status != nil }) {
			t.Errorf("%+v %v", all, err)
		}
	})
	t.Run("NAMESPACE", func(t *testing.T) {
		c := login(t, env, mode)
		offered(t, c, "NAMESPACE")
		if n, err := c.Namespaces(livetest.Context(t)); err != nil {
			t.Errorf("%+v %v", n, err)
		}
	})
	t.Run("ID", func(t *testing.T) {
		c := login(t, env, mode)
		offered(t, c, "ID")
		if id, err := c.ID(livetest.Context(t), map[string]string{"name": "live test"}); err != nil {
			t.Errorf("%v %v", id, err)
		}
	})
}
