package render_test

import (
	"bytes"
	"fmt"
	"log"
	"strings"

	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/render"
)

func example() *eml.Message {
	m, err := eml.Parse([]byte("From: ann@example.org\r\nTo: bob@example.org\r\nSubject: Figures\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/html\r\n\r\n<p>The quarter closed well.</p>"))
	if err != nil {
		log.Fatal(err)
	}
	return m
}

func ExamplePDF() {
	var w bytes.Buffer
	res, err := render.PDF(&w, example(), render.WithPage(render.Letter))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Pages, bytes.HasPrefix(w.Bytes(), []byte("%PDF-")))
	// Output: 1 true
}

func ExamplePNG() {
	res, err := render.PNG(example(), func(p render.Page) error {
		fmt.Println("page", p.Number, bytes.HasPrefix(p.PNG, []byte("\x89PNG")))
		return nil
	}, render.WithScale(2), render.WithDisplay(display.WithoutHeader()))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Written)
	// Output:
	// page 1 true
	// 1
}

func ExampleDocument() {
	html, _, err := render.Document(example())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(strings.Contains(html, "<title>Figures</title>"))
	// Output: true
}
