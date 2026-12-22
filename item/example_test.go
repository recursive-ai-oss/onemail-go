package item_test

import (
	"fmt"

	"recursiveai.org/go/onemail/item"
)

func ExampleFlags() {
	flags := item.FlagSeen | item.FlagFlagged
	fmt.Println(flags, flags.Has(item.FlagDraft))
	// Output: seen|flagged false
}
