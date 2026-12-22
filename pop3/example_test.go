package pop3_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"

	"recursiveai.org/go/onemail/pop3"
	"recursiveai.org/go/onemail/sasl"
)

// example starts a stand-in for a server on this machine.
func example(replies map[string][]string) (address string, stop func()) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() {
		if nc, err := l.Accept(); err == nil {
			defer nc.Close()
			(&server{replies: replies}).serve(nc)
		}
	}()
	return l.Addr().String(), func() { l.Close() }
}

func ExampleClient_Messages() {
	address, stop := example(map[string][]string{
		"CAPA":   capa("PIPELINING", "UIDL"),
		"UIDL":   {"+OK\r\n1 whqtswO00WBw\r\n2 QhdPYR\r\n."},
		"RETR 1": {"+OK\r\nSubject: First\r\n\r\nHello\r\n."},
		"RETR 2": {"+OK\r\nSubject: Second\r\n\r\nHello again\r\n."},
	})
	defer stop()

	ctx := context.Background()
	// NoTLS and insecure authentication only because the example's server is
	// on this machine.
	c, err := pop3.Connect(ctx, address, pop3.WithSecurity(pop3.NoTLS), pop3.WithAllowInsecureAuth(),
		pop3.WithCredentials(sasl.Credentials{Username: "me", Password: "secret"}))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer c.Close()
	entries, err := c.UIDL(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	var numbers []int
	for _, e := range entries {
		numbers = append(numbers, e.Number)
	}
	for msg, err := range c.Messages(ctx, numbers) {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(subject(msg))
	}
	if err := c.Delete(ctx, numbers...); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(c.Quit(ctx))
	// Output:
	// First
	// Second
	// <nil>
}

func ExampleConn_Multiline() {
	address, stop := example(map[string][]string{"TOP": {"+OK\r\nSubject: Dots\r\n\r\n..a line\r\n."}})
	defer stop()

	ctx := context.Background()
	c, err := pop3.Dial(ctx, address)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer c.Close()
	if _, err := c.Greeting(ctx); err != nil {
		fmt.Println(err)
		return
	}
	response, body, err := c.Multiline(ctx, "TOP", "1 1")
	if err != nil || body == nil {
		fmt.Println(response, err)
		return
	}
	var text strings.Builder
	if _, err := io.Copy(&text, body); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%q\n", text.String())
	// Output: "Subject: Dots\r\n\r\n.a line\r\n"
}
