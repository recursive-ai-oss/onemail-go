package olm_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/olm"
)

func withAttachment(t *testing.T, size int, opts ...olm.Option) (*olm.Archive, *olm.Item, item.Content) {
	t.Helper()
	const url = inbox + "att/big.bin"
	data := archive(t,
		file{inbox + "a.xml", emails(email("hello",
			`<OPFMessageCopyAttachmentList><messageAttachment OPFAttachmentName="big.bin" OPFAttachmentURL="`+url+`"/></OPFMessageCopyAttachmentList>`))},
		file{url, strings.Repeat("x", size)})
	path := filepath.Join(t.TempDir(), "a.olm")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := olm.Open(path, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	list := items(t, a)
	attachments, err := list[0].Attachments()
	if err != nil || len(attachments) != 1 {
		t.Fatal(len(attachments), err)
	}
	return a, list[0], attachments[0].Content
}

var modes = map[string][]olm.Option{"plain": nil, "recovery": {olm.WithRecovery()}}

// Closing a reader or the archive says nothing about the entry: the read fails,
// and the attachment is not taken to be damaged.
func TestReadAfterClose(t *testing.T) {
	for name, opts := range modes {
		for _, what := range []string{"reader", "archive"} {
			t.Run(name+"/"+what, func(t *testing.T) {
				a, it, c := withAttachment(t, 1<<20, opts...)
				r, err := c.Open()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.ReadFull(r, make([]byte, 10)); err != nil {
					t.Fatal(err)
				}
				if what == "reader" {
					r.Close()
				} else {
					a.Close()
				}
				// What a reader already holds it may still give, but never a part
				// of the content as if it were all of it.
				n, err := io.Copy(io.Discard, r)
				if !errors.Is(err, fs.ErrClosed) && (what == "reader" || err != nil || n != 1<<20-10) {
					t.Error("read:", n, err)
				}
				if _, err := c.Open(); what == "archive" && !errors.Is(err, fs.ErrClosed) {
					t.Error("open:", err)
				}
				if n, _ := c.Size(); n != 1<<20 || item.Incomplete(c) || len(a.Defects()) != 0 {
					t.Error("size", n, "incomplete", item.Incomplete(c), a.Defects())
				}
				if what != "archive" {
					return
				}
				if _, err := compose.Forward(it); !errors.Is(err, fs.ErrClosed) {
					t.Error("forward:", err)
				}
			})
		}
	}
}

// An attachment's reader, and then the archive, are closed while another
// goroutine reads. The read gives all the data or an error.
func TestCloseDuringRead(t *testing.T) {
	const size = 4 << 20
	for name, opts := range modes {
		for _, what := range []string{"reader", "archive"} {
			t.Run(name+"/"+what, func(t *testing.T) {
				for range 4 {
					a, _, c := withAttachment(t, size, opts...)
					r, err := c.Open()
					if err != nil {
						t.Fatal(err)
					}
					started := make(chan struct{})
					var wait sync.WaitGroup
					wait.Add(1)
					go func() {
						defer wait.Done()
						n, err := io.CopyN(io.Discard, r, 1024)
						close(started)
						if err == nil {
							var more int64
							more, err = io.Copy(io.Discard, r)
							n += more
						}
						switch {
						case err == nil && n != size:
							t.Errorf("%d bytes and no error", n)
						case err != nil && !errors.Is(err, fs.ErrClosed):
							t.Error(err)
						}
					}()
					<-started
					if what == "reader" {
						r.Close()
					} else {
						a.Close()
					}
					wait.Wait()
					if item.Incomplete(c) {
						t.Error("incomplete")
					}
				}
			})
		}
	}
}

// An archive closed while its items are listed ends the listing with an error.
// Recovery, which reads each attachment as it goes, must not call that damage.
func TestCloseDuringListing(t *testing.T) {
	var records []string
	files := []file{{name: inbox + "a.xml"}}
	for _, name := range []string{"one", "two"} {
		url := inbox + "att/" + name
		records = append(records, email(name, `<OPFMessageCopyAttachmentList><messageAttachment OPFAttachmentURL="`+url+`"/></OPFMessageCopyAttachmentList>`))
		files = append(files, file{url, strings.Repeat(name, 1000)})
	}
	files[0].data = emails(records...)
	path := filepath.Join(t.TempDir(), "a.olm")
	if err := os.WriteFile(path, archive(t, files...), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := olm.Open(path, olm.WithRecovery())
	if err != nil {
		t.Fatal(err)
	}
	var listed int
	var failed error
	for _, err := range a.Messages() {
		if err != nil {
			failed = err
			break
		}
		listed++
		a.Close()
	}
	if listed != 1 || !errors.Is(failed, fs.ErrClosed) || len(a.Defects()) != 0 || len(a.Damage()) != 0 {
		t.Error(listed, failed, a.Defects(), a.Damage())
	}
}
