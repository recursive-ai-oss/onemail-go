package imap_test

import (
	"context"
	"fmt"
	"strings"

	"recursiveai.org/go/onemail/imap"
)

func example(replies map[string]string) (context.Context, *imap.Client, *fakeServer) {
	s := newFakeServer("* PREAUTH [CAPABILITY IMAP4rev1 IDLE MOVE SORT THREAD=REFERENCES UIDPLUS] ready", replies)
	ctx := context.Background()
	// A real server is dialled with imap.WithSecurity(imap.TLS) on port 993, then
	// client.Login.
	// This stand-in server has no TLS.
	c, err := imap.Dial(ctx, s.address, imap.WithSecurity(imap.NoTLS))
	if err != nil {
		panic(err)
	}
	return ctx, c, s
}

func ExampleClient_Fetch() {
	ctx, c, s := example(map[string]string{
		"SELECT": "* 2 EXISTS\r\n",
		"FETCH": "* 1 FETCH (UID 4 FLAGS (\\Seen) ENVELOPE (NIL \"Lunch\" NIL NIL NIL NIL NIL NIL NIL NIL))\r\n" +
			"* 2 FETCH (UID 9 FLAGS () ENVELOPE (NIL \"Minutes\" NIL NIL NIL NIL NIL NIL NIL NIL))\r\n",
	})
	defer s.close()
	defer c.Close()

	box, err := c.Select(ctx, "INBOX")
	if err != nil {
		panic(err)
	}
	fmt.Println(box.Exists, "messages")
	for m, err := range c.Fetch(ctx, imap.SeqAll(), imap.FetchUID(), imap.FetchFlags(), imap.FetchEnvelope()) {
		if err != nil {
			panic(err)
		}
		fmt.Println(m.UID, m.Flags, m.Envelope.Subject)
	}
	// Output:
	// 2 messages
	// 4 [\Seen] Lunch
	// 9 [] Minutes
}

func ExampleClient_Search() {
	ctx, c, s := example(map[string]string{"UID SEARCH": "* SEARCH 4 9\r\n"})
	defer s.close()
	defer c.Close()

	found, err := c.Search(ctx, imap.And(imap.Unseen(), imap.From("alice")), imap.ReturnUIDs())
	if err != nil {
		panic(err)
	}
	fmt.Println(found.Set(), found.Set().IsUID())
	// Output: 4,9 true
}

func ExampleClient_Download() {
	ctx, c, s := example(map[string]string{"UID FETCH": "* 1 FETCH (UID 4 BODY[] {18}\r\nSubject: Hi\r\n\r\nHi\r\n)\r\n"})
	defer s.close()
	defer c.Close()

	var w strings.Builder // any io.Writer, such as a file
	n, err := c.Download(ctx, 4, "", &w)
	if err != nil {
		panic(err)
	}
	fmt.Println(n, "bytes")
	// Output: 18 bytes
}

func ExampleClient_Append() {
	ctx, c, s := example(nil)
	defer s.close()
	defer c.Close()

	_, err := c.Append(ctx, "Drafts", imap.AppendMessage{Data: []byte("Subject: draft\r\n\r\n"), Flags: []string{`\Draft`}})
	fmt.Println(err)
	// Output: <nil>
}

func ExampleClient_Idle() {
	ctx, c, s := example(map[string]string{"IDLE": "* 3 EXISTS\r\n"})
	defer s.close()
	defer c.Close()

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	for e, err := range c.Idle(ctx) {
		if err != nil {
			panic(err)
		}
		fmt.Println(e.Kind, e.Count)
		stop() // ends IDLE; the client stays usable
	}
	// Output: exists 3
}

func ExampleClient_Move() {
	ctx, c, s := example(map[string]string{"UID MOVE": "* OK [COPYUID 7 4 12] moved\r\n"})
	defer s.close()
	defer c.Close()

	res, err := c.Move(ctx, imap.UIDs(4), "Archive")
	if err != nil {
		panic(err)
	}
	fmt.Println(res.Source, res.Destination)
	// Output: [4] [12]
}

func ExampleConn_Execute() {
	ctx, c, s := example(map[string]string{"GETQUOTAROOT": "* QUOTAROOT INBOX \"\"\r\n"})
	defer s.close()
	defer c.Close()

	res, err := c.Conn().Execute(ctx, imap.NewCommand("GETQUOTAROOT").Mailbox("INBOX"))
	if err != nil {
		panic(err)
	}
	fmt.Println(res.OK(), res.Untagged[0].Name, res.Untagged[0].Data[0].Text())
	// Output: true QUOTAROOT INBOX
}
