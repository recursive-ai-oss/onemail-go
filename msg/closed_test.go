package msg_test

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"sync"
	"testing"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/msg"
)

// largeFile writes a message file that is too large to be read whole.
func largeFile(t *testing.T, attachment []byte) string {
	t.Helper()
	draft := eml.Draft{From: []eml.Address{{Addr: "a@example.org"}}, To: []eml.Address{{Addr: "b@example.org"}}, Subject: "hello", Text: "body",
		Attachments: []eml.Attachment{{FileName: "big.bin", Content: item.Bytes(attachment)}}}
	built, err := draft.Message()
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := convert.FromMIME(built)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "large.msg")
	if _, err := msg.WriteFile(path, m); err != nil {
		t.Fatal(err)
	}
	return path
}

// An attachment's reader, and then the file, are closed while another
// goroutine reads. The read gives all the data or an error.
func TestCloseDuringRead(t *testing.T) {
	want := bytes.Repeat([]byte("onemail "), 5<<17)
	path := largeFile(t, want)
	for _, closeFile := range []bool{false, true} {
		for range 8 {
			f, err := msg.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			list, err := f.Message().Attachments()
			if err != nil || len(list) != 1 {
				t.Fatal(len(list), err)
			}
			r, err := list[0].Content.Open()
			if err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{})
			var wait sync.WaitGroup
			wait.Add(1)
			go func() {
				defer wait.Done()
				var got bytes.Buffer
				_, err := io.CopyN(&got, r, 1024)
				close(started)
				if err == nil {
					_, err = io.Copy(&got, r)
				}
				switch {
				case err == nil && !bytes.Equal(got.Bytes(), want):
					t.Errorf("%d bytes of %d and no error", got.Len(), len(want))
				case err != nil && !errors.Is(err, fs.ErrClosed):
					t.Error(err)
				}
			}()
			<-started
			if err := r.Close(); err != nil {
				t.Error(err)
			}
			if closeFile {
				if err := f.Close(); err != nil {
					t.Error(err)
				}
			}
			wait.Wait()
			f.Close()
		}
	}
}

// What a closed file no longer gives is an error, not an empty value.
func TestReadAfterClose(t *testing.T) {
	path := largeFile(t, make([]byte, 5<<20))
	f, err := msg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.Message().Attachments()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := list[0].Content.Open()
	if err == nil {
		_, err = io.ReadAll(r)
	}
	if !errors.Is(err, fs.ErrClosed) {
		t.Error("attachment:", err)
	}
	_, _, err = convert.ToMIME(f.Message(), convert.WithoutIncompleteAttachments())
	if !errors.Is(err, fs.ErrClosed) {
		t.Error("ToMIME:", err)
	}
}
