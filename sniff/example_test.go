package sniff_test

import (
	"fmt"

	"recursiveai.org/go/onemail/sniff"
)

func ExampleBytes() {
	fmt.Println(sniff.Bytes([]byte("Subject: hello\r\n\r\n")), sniff.ByName("Archive.PST"))
	// Output: eml pst
}
