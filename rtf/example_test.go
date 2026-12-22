package rtf_test

import (
	"fmt"

	"recursiveai.org/go/onemail/rtf"
)

func ExampleDecompress() {
	packed := rtf.Compress([]byte(`{\rtf1\ansi Hello}`))
	plain, err := rtf.Decompress(packed)
	fmt.Printf("%s %v %d %v\n", plain.Data, plain.CRCVerified, len(plain.Defects), err)
	// Output: {\rtf1\ansi Hello} true 0 <nil>
}

func ExampleCompress() {
	h, _ := rtf.ParseHeader(rtf.Compress([]byte(`{\rtf1 WXYZWXYZWXYZWXYZWXYZ}`)))
	fmt.Println(h.CompressedSize, h.RawSize, h.Type == rtf.Compressed)
	// Output: 26 28 true
}

func ExampleStore() {
	h, _ := rtf.ParseHeader(rtf.Store([]byte(`{\rtf1}`)))
	fmt.Println(h.RawSize, h.Type == rtf.Uncompressed)
	// Output: 7 true
}

func ExampleParseHeader() {
	_, ok := rtf.ParseHeader([]byte("short"))
	fmt.Println(ok)
	// Output: false
}

func ExampleDeencapsulate() {
	body, _ := rtf.Deencapsulate([]byte(`{\rtf1\ansi\fromhtml1 {\*\htmltag64 <p>}Hi{\*\htmltag72 </p>}}`))
	fmt.Println(body.Kind, body.Text)
	// Output: html <p>Hi</p>
}

func ExampleDetect() {
	fmt.Println(rtf.Detect([]byte(`{\rtf1\ansi\fromtext x}`)), rtf.Detect([]byte(`{\rtf1 x}`)))
	// Output: plain-text none
}

func ExampleEncapsulateHTML() {
	body, _ := rtf.Deencapsulate(rtf.EncapsulateHTML("<p>Caf\u00e9 &amp; bar</p>"))
	fmt.Println(body.Text)
	// Output: <p>Café &amp; bar</p>
}

func ExampleEncapsulateText() {
	body, _ := rtf.Deencapsulate(rtf.EncapsulateText("one\ntwo"))
	fmt.Printf("%q\n", body.Text)
	// Output: "one\r\ntwo"
}

func ExampleToHTML() {
	page, _ := rtf.ToHTML([]byte(`{\rtf1\ansi Some \b bold\b0  words\par}`))
	fmt.Println(page.HTML)
	fmt.Println(page.Text)
	// Output:
	// <div class="rtf-body" style="white-space:pre-wrap;font-size:12pt"><p>Some <b>bold</b> words</p></div>
	// Some bold words
}

func ExampleNewTokenizer() {
	t := rtf.NewTokenizer([]byte(`{\li-720 a\'e9}`))
	for tok, ok := t.Next(); ok; tok, ok = t.Next() {
		fmt.Printf("%v name=%q param=%d data=%q\n", tok.Kind, tok.Name, tok.Param, tok.Data)
	}
	// Output:
	// group-start name="" param=0 data=""
	// control-word name="li" param=-720 data=""
	// text name="" param=0 data="a"
	// hex-escape name="" param=0 data=""
	// group-end name="" param=0 data=""
}

func ExampleWithLimits() {
	_, err := rtf.Decompress(rtf.Compress([]byte(`{\rtf1 too long}`)), rtf.WithLimits(rtf.Limits{MaxDecompressedBytes: 4}))
	fmt.Println(err)
	// Output: onemail: decompressed size limit exceeded (4)
}

func ExampleWithCodePages() {
	utf8 := func(int) (func([]byte) string, bool) {
		return func(b []byte) string { return string(b) }, true
	}
	page, _ := rtf.ToHTML([]byte(`{\rtf1\ansi \'c3\'a9}`), rtf.WithCodePages(utf8))
	fmt.Println(page.Text)
	// Output: é
}

func ExampleWithContentIDs() {
	document := `{\rtf1{\pict\pngblip 89504e470d0a1a0a}}`
	page, _ := rtf.ToHTML([]byte(document), rtf.WithContentIDs())
	fmt.Println(page.Images[0].ContentID, page.Images[0].ContentType)
	// Output: rtfimage1 image/png
}
