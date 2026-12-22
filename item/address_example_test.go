package item_test

import (
	"fmt"

	"recursiveai.org/go/onemail/item"
)

func ExampleAddress_String() {
	fmt.Println(item.Address{Name: "Ann Example", Addr: "ann@example.org"})
	fmt.Println(item.Address{Name: "Example, Ann", Addr: "ann@example.org"})
	fmt.Println(item.Address{Addr: "ann@example.org"})
	// Output:
	// Ann Example <ann@example.org>
	// "Example, Ann" <ann@example.org>
	// ann@example.org
}
