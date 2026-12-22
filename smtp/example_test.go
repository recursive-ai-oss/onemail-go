package smtp_test

import (
	"context"
	"fmt"
	"net"

	"recursiveai.org/go/onemail/smtp"
)

func ExampleClient_Send() {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer l.Close()
	go func() { // a stand-in for a submission server
		if nc, err := l.Accept(); err == nil {
			defer nc.Close()
			(&server{ext: []string{"PIPELINING"}}).serve(nc)
		}
	}()
	address := l.Addr().String()

	ctx := context.Background()
	// NoTLS only because the example's server is on this machine.
	c, err := smtp.Connect(ctx, address, smtp.WithSecurity(smtp.NoTLS))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer c.Close()
	result, err := c.Send(ctx, smtp.FromBytes([]byte(
		"From: alice@example.com\r\nTo: bob@example.com\r\nSubject: Lunch\r\n\r\nNoon?\r\n")))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(result.Delivered(), result.Accepted(), result.Data.String())
	c.Quit(ctx)
	// Output: true [bob@example.com] 250 2.0.0 queued
}

func ExampleMailCommand() {
	line, err := smtp.MailCommand("alice@example.com", smtp.MailOptions{Body: "8BITMIME", EnvelopeID: "order 7"})
	fmt.Println(line, err)
	// Output: MAIL FROM:<alice@example.com> BODY=8BITMIME ENVID=order+207 <nil>
}

func ExampleNormalize() {
	// Do this before signing: it is what a Client would send.
	fmt.Printf("%q\n", smtp.Normalize([]byte("Subject: x\n\nbody\r")))
	// Output: "Subject: x\r\n\r\nbody\r\n"
}
