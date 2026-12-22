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
