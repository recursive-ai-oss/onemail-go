package convert_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
)

// inbox writes a one-message mbox into a new directory.
func inbox() (dir, name string) {
	dir, err := os.MkdirTemp("", "example")
	if err != nil {
		panic(err)
	}
	name = filepath.Join(dir, "inbox.mbox")
	if err := os.WriteFile(name, []byte("From ada@example.org Tue Mar  5 10:00:00 2024\n"+
		"From: ada@example.org\nSubject: Hello\n\nHi.\n\n"), 0o600); err != nil {
		panic(err)
	}
	return dir, name
}

type printer struct{}

func (printer) Write(_ context.Context, e *convert.StoreEntry) (string, error) {
	fmt.Println(e.Kind, e.Subject, e.Extension)
	return "", nil
}
func (printer) Commit() error { return nil }
func (printer) Close() error  { return nil }

func ExampleStoreTo() {
	dir, name := inbox()
	defer os.RemoveAll(dir)
	if _, err := convert.StoreTo(context.Background(), name, printer{}, convert.TargetEML); err != nil {
		panic(err)
	}
	// Output: message Hello .eml
}

func ExampleNewSink() {
	dir, name := inbox()
	defer os.RemoveAll(dir)
	sink, err := convert.NewSink(filepath.Join(dir, "out"), convert.TargetMaildir)
	if err != nil {
		panic(err)
	}
	defer sink.Close()
	report, err := convert.StoreTo(context.Background(), name, sink, convert.TargetMaildir)
	if err != nil {
		panic(err)
	}
	fmt.Println(report.Written, "written")
	// Output: 1 written
}

func ExampleConvertItem() {
	m, err := eml.Parse([]byte("Subject: Hello\r\n\r\nHi.\r\n"))
	if err != nil {
		panic(err)
	}
	data, _, err := convert.ConvertItem(m, convert.TargetMSG)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(data) > 0)
	// Output: true
}

func ExampleItemToMIME() {
	source, err := eml.Parse([]byte("From: ada@example.org\r\nSubject: Hello\r\n\r\nHi.\r\n"))
	if err != nil {
		panic(err)
	}
	m, _, err := convert.ItemToMIME(source)
	if err != nil {
		panic(err)
	}
	fmt.Println(m.Root.Header.Get("Subject"))
	// Output: Hello
}

func ExampleCompactPST() {
	dir, name := inbox()
	defer os.RemoveAll(dir)
	full := filepath.Join(dir, "mail.pst")
	if _, err := convert.Store(context.Background(), name, full, convert.TargetPST); err != nil {
		panic(err)
	}
	report, err := convert.CompactPST(context.Background(), full, filepath.Join(dir, "compact.pst"))
	if err != nil {
		panic(err)
	}
	fmt.Println(report.Written, "written")
	// Output: 1 written
}

func ExampleFidelity() {
	cell, _ := convert.Fidelity(convert.SourceMIME, convert.TargetEML)
	fmt.Println(cell.Content, cell.Flags)
	// Output: exact lost
}
