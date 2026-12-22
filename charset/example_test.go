package charset_test

import (
	"fmt"

	"recursiveai.org/go/onemail/charset"
)

func ExampleLookup() {
	e, ok := charset.Lookup("ISO-2022-JP")
	if !ok {
		return
	}
	text, issues := e.Decode([]byte("\x1b$BF|K\\\x1b(B"))
	fmt.Println(e.Name(), text, len(issues))
	// Output: iso-2022-jp 日本 0
}

func ExampleCodePage() {
	e, _ := charset.CodePage(437)
	text, _ := e.Decode([]byte{0x87, 'a'})
	fmt.Println(e.Name(), text)
	// Output: cp437 ça
}

func ExampleEncoding_Encode() {
	latin1, _ := charset.Lookup("iso-8859-1")
	b, issues := latin1.Encode("10 €")
	fmt.Printf("%q %s at %d\n", b, issues[0].Kind, issues[0].Offset)
	// Output: "10 ?" unencodable at 3
}

func ExampleEncodeModifiedUTF7() {
	fmt.Println(string(charset.EncodeModifiedUTF7("Entwürfe")))
	// Output: Entw&APw-rfe
}

func ExampleDecodeModifiedUTF7() {
	name, _ := charset.DecodeModifiedUTF7([]byte("Entw&APw-rfe"))
	fmt.Println(name)
	// Output: Entwürfe
}

func ExampleDecodeUnknown() {
	fmt.Println(charset.DecodeUnknown([]byte("caf\xe9")))
	// Output: café
}
