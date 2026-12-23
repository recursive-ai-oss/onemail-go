package convert_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/tnef"
)

type output struct{ b []byte }

func (o *output) WriteAt(p []byte, off int64) (int, error) {
	if n := int(off) + len(p); n > len(o.b) {
		o.b = append(o.b, make([]byte, n-len(o.b))...)
	}
	return copy(o.b[off:], p), nil
}

func (o *output) Truncate(n int64) error {
	o.b = append(o.b, make([]byte, max(0, int(n)-len(o.b)))...)[:n]
	return nil
}

func (o *output) Sync() error { return nil }

// stored builds a store holding one message and reads it back, after change
// has had its way with the file.
func fromStore(t *testing.T, m *mapi.Message, change func([]byte), opts ...pst.Option) *pst.Message {
	t.Helper()
	var out output
	b, err := pst.NewBuilder(&out, pst.WithEncryption(0))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := b.IPMSubtree().AddMessage(m); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(out.b)
	}
	s, err := pst.NewFile(bytes.NewReader(out.b), int64(len(out.b)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	for x, err := range s.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	t.Fatal("no message")
	return nil
}

func filed(data []byte) *mapi.Message {
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
	for range 2 {
		m.AddRecipient(mapi.NewRecipient(mapi.Int32(mapi.ID(0x0c15), 1), mapi.String(mapi.ID(0x3003), "a@example.com")))
	}
	m.AddAttachment(mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, 1),
		mapi.String(mapi.PidTagAttachLongFilename, "a.bin"), mapi.Binary(mapi.PidTagAttachDataBinary, data)))
	return m
}

// writers are the ways an Outlook item leaves as one of its own.
func writers(t *testing.T, m func() item.Item) map[string]item.LossReport {
	t.Helper()
	plain := func() *mapi.Message { x, _ := mapi.Of(m()); return x }
	out := map[string]item.LossReport{}
	save := func(name string, r item.LossReport, err error) {
		if err != nil {
			t.Fatal(name, err)
		}
		out[name] = r
	}
	_, r, err := convert.ToMIME(plain())
	save("ToMIME", r, err)
	_, r, err = convert.To(m(), item.FormatMSG)
	save("To msg", r, err)
	_, r, err = convert.To(m(), item.FormatTNEF)
	save("To tnef", r, err)
	var b bytes.Buffer
	r, err = msg.Write(&b, plain())
	save("msg.Write", r, err)
	b.Reset()
	r, err = tnef.Write(&b, plain())
	save("tnef.Write", r, err)
	return out
}

// An attachment a reader marked Missing is reported by every writer.
func TestMissingAttachmentReported(t *testing.T) {
	for name, report := range writers(t, func() item.Item {
		m := filed(nil)
		list, _ := m.AttachmentTable()
		data, _ := list[0].Props.Get(mapi.PidTagAttachDataBinary)
		list[0].Props.Delete(data.Key())
		list[0].Missing = true
		return m
	}) {
		if !lost(report, convert.CodeAttachmentIncomplete) && !lost(report, convert.CodeAttachmentWithoutData) {
			t.Error(name, report)
		}
	}
}

// What a limit left out of a message is reported by whatever is made of it,
// also when it was the recipients alone or the message's own properties.
func TestCutMessageReported(t *testing.T) {
	for name, limits := range map[string]pst.Limits{
		"sound":      {},
		"recipients": {MaxRecipients: 1},
		"all":        {MaxWalkBytes: 1},
	} {
		for writer, report := range writers(t, func() item.Item {
			return fromStore(t, filed([]byte("data")), nil, pst.WithLimits(limits))
		}) {
			said := lost(report, convert.CodeLimitExceeded) || lost(report, msg.DefectLimitReached)
			if said != (name != "sound") {
				t.Error(name, writer, report)
			}
		}
	}
}

// Content that fails its checksum is carried, and a conversion of the one
// message says so (MS-PST section 5.3).
func TestChecksumReported(t *testing.T) {
	data := bytes.Repeat([]byte("checked content "), 700)
	for _, damaged := range []bool{false, true} {
		change := func(b []byte) {
			if damaged {
				b[bytes.Index(b, data[:64])] ^= 1
			}
		}
		for _, to := range []item.Format{item.FormatMSG, item.FormatTNEF, item.FormatEML} {
			out, report, err := convert.To(fromStore(t, filed(data), change), to)
			if err != nil {
				t.Fatal(err)
			}
			if len(out) < len(data) || lost(report, convert.CodeChecksumMismatch) != damaged {
				t.Error(to, damaged, len(out), report)
			}
		}
	}
}

// Wherever a limit falls, in a message or one attached to it, every writer
// still writes, and says that something was left out.
func TestCutAttachedMessageReported(t *testing.T) {
	message := func() *mapi.Message {
		m := filed([]byte("data"))
		inner := filed([]byte("inner data"))
		inner.Props.Set(mapi.String(mapi.PidTagSubject, "inner"))
		a := mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, 5))
		a.SetMessage(inner)
		m.AddAttachment(a)
		return m
	}
	cut := 0
	for most := int64(64); most <= 8192; most += 64 {
		read := func() item.Item {
			return fromStore(t, message(), nil, pst.WithLimits(pst.Limits{MaxExpandedBytes: most}))
		}
		reports := writers(t, read)
		if len(reports["ToMIME"]) == 0 || !lost(reports["ToMIME"], convert.CodeLimitExceeded) &&
			!lost(reports["ToMIME"], convert.CodeAttachmentWithoutData) {
			continue
		}
		cut++
		for name, r := range reports {
			if !lost(r, convert.CodeLimitExceeded) && !lost(r, msg.DefectLimitReached) &&
				!lost(r, convert.CodeAttachmentIncomplete) && !lost(r, convert.CodeAttachmentWithoutData) {
				t.Error(most, name, r)
			}
		}
		if _, _, err := convert.To(read(), item.FormatEML); err != nil {
			t.Error(most, err)
		}
	}
	if cut == 0 {
		t.Fatal("no limit cut anything")
	}
}
