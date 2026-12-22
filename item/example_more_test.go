package item_test

import (
	"errors"
	"fmt"
	"io"

	"recursiveai.org/go/onemail/item"
)

func ExampleBytes() {
	c := item.Bytes([]byte("attached"))
	r, _ := c.Open()
	defer r.Close()
	b, _ := io.ReadAll(r)
	size, _ := c.Size()
	fmt.Println(string(b), size)
	// Output: attached 8
}

func ExampleLimitError() {
	var err error = &item.LimitError{Limit: "expansion", Max: 100}
	var limit *item.LimitError
	fmt.Println(errors.As(err, &limit), limit.Limit, limit.Max)
	// Output: true expansion 100
}
