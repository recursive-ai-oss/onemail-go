package mapi_test

import (
	"fmt"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
)

func ExampleOf() {
	// A message of a store wraps a mapi.Message; a MIME message has none.
	for _, it := range []item.Item{mapi.NewMessage(), &pst.Message{Message: mapi.NewMessage()}, &eml.Message{}} {
		_, ok := mapi.Of(it)
		fmt.Println(ok)
	}
	// Output:
	// true
	// true
	// false
}
