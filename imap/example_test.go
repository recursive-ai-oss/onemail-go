package imap_test

import (
	"fmt"
	"strings"

	"recursiveai.org/go/onemail/imap"
)

func ExampleReader() {
	r := imap.NewReader(strings.NewReader("* 7 FETCH (UID 42 FLAGS (\\Seen))\r\n"), imap.Limits{})
	res, err := r.ReadResponse()
	if err != nil {
		panic(err)
	}
	msg, _ := res.Fetch()
	fmt.Println(msg.Seq, msg.UID, msg.Flags)
	// Output: 7 42 [\Seen]
}

func ExampleSeqNums() {
	fmt.Println(imap.SeqNums(9, 1, 2, 3, 10, 5))
	// Output: 1:3,5,9:10
}
