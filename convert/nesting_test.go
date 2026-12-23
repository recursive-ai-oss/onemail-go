package convert_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/tnef"
)

// attached returns a message that holds next(it) n times.
func attached(n int, next func(*mapi.Message) *mapi.Message) *mapi.Message {
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagSubject, "s"))
	inner := next(m)
	for range n {
		a := mapi.NewAttachment()
		a.SetMessage(inner)
		m.AddAttachment(a)
	}
	return m
}

// A message built in memory can be attached to itself, at once or through
// another. Each writer leaves those attachments out and says so: followed, the
// two of each level would be 2^depth messages.
func TestSelfAttached(t *testing.T) {
	itself := attached(2, func(m *mapi.Message) *mapi.Message { return m })
	through := attached(2, func(m *mapi.Message) *mapi.Message {
		return attached(2, func(*mapi.Message) *mapi.Message { return m })
	})
	for name, m := range map[string]*mapi.Message{"itself": itself, "through another": through} {
		// The attachments of the innermost message are the ones left out.
		want := 2
		if m == through {
			want = 4
		}
		_, losses, err := convert.ToMIME(m)
		if err != nil || count(losses, convert.CodeEmbeddedMessageTooDeep) != want {
			t.Errorf("%s: ToMIME: %d losses, %v", name, len(losses), err)
		}
		if losses, err = tnef.Write(io.Discard, m); err != nil || len(losses) != want {
			t.Errorf("%s: TNEF: %d losses, %v", name, len(losses), err)
		}
		var refused *msg.WriteError
		if losses, err = msg.Check(m); !errors.As(err, &refused) || count(losses, msg.CodeEmbeddingTooDeep) != want {
			t.Errorf("%s: MSG: %d losses, %v", name, len(losses), err)
		}
		var defects []item.Code
		b, err := pst.Create(filepath.Join(t.TempDir(), "a.pst"))
		if err != nil {
			t.Fatal(err)
		}
		f, err := b.Root().CreateFolder("x", "IPF.Note")
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.AddMessage(m)
		for _, d := range b.Defects() {
			defects = append(defects, d.Code)
		}
		if err = errors.Join(err, b.Close()); err != nil || len(defects) == 0 || defects[0] != pst.DefectEmbeddingTooDeep {
			t.Errorf("%s: PST: %v, %v", name, defects, err)
		}
	}
}

// Items that each hold many more are read up to the number of messages of one
// conversion, not to the power of the depth.
func TestItemToMIMEBound(t *testing.T) {
	m := attached(3, func(m *mapi.Message) *mapi.Message { return m })
	_, losses, err := convert.ItemToMIME(m, convert.WithLimits(convert.Limits{MaxMessages: 10}))
	// Nine attached messages are built; each of the ten built has three
	// attachments.
	if err != nil || count(losses, convert.CodeEmbeddedMessageTooDeep) != 30-9 {
		t.Errorf("%d losses, %v", len(losses), err)
	}
}

func count(losses item.LossReport, code item.Code) (n int) {
	for _, l := range losses {
		if l.Code == code {
			n++
		}
	}
	return n
}

// An archive can name an attachment whose file it does not hold. That is a loss,
// not an empty file; an empty file the archive does hold is kept.
func TestOLMAttachmentMissing(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range map[string]string{
		"Local/com.microsoft.__Messages/Inbox/message_00001.xml": "<emails><email><OPFMessageCopySubject>s</OPFMessageCopySubject>" +
			"<OPFMessageCopyAttachmentList>" +
			`<messageAttachment OPFAttachmentName="gone.txt" OPFAttachmentURL="Local/gone"/>` +
			`<messageAttachment OPFAttachmentName="empty.txt" OPFAttachmentURL="Local/empty"/>` +
			"</OPFMessageCopyAttachmentList></email></emails>",
		"Local/empty": "",
	} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, data)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	a, err := olm.NewFile(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for it, err := range a.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		for _, to := range []item.Format{item.FormatEML, item.FormatMSG} {
			data, losses, err := convert.To(it, to)
			if err != nil || count(losses, convert.CodeAttachmentWithoutData) != 1 {
				t.Errorf("%v: %v, %v", to, losses, err)
			}
			if bytes.Contains(data, []byte("gone.txt")) {
				t.Errorf("%v: the missing file is written", to)
			}
			if to == item.FormatEML && !bytes.Contains(data, []byte("empty.txt")) {
				t.Error("the empty file is left out")
			}
		}
	}
}
