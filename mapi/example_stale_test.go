package mapi_test

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onemail/mapi"
)

func ExampleWithStaleCheck() {
	gone := errors.New("the source has moved on")
	var lost bool
	m := mapi.NewMessage(
		mapi.WithStaleCheck(func() error {
			if lost {
				return gone
			}
			return nil
		}),
		mapi.WithRecipients(func() ([]*mapi.Recipient, error) { return nil, gone }),
	)
	fmt.Println(m.Stale())
	lost = true
	fmt.Println(m.Stale())
	// Output:
	// <nil>
	// the source has moved on
}
