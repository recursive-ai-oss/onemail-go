package convert_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/tnef"
)

// shortOfRecipients is a message of the class whose recipient table fails after one row.
func shortOfRecipients(class string) *mapi.Message {
	m := mapi.NewMessage(mapi.WithRecipients(func() ([]*mapi.Recipient, error) {
		return []*mapi.Recipient{mapi.NewRecipient(
			mapi.Int32(mapi.PidTagRecipientType, int32(mapi.RecipientTo)),
			mapi.String(mapi.PidTagEmailAddress, "ann@example.org"),
			mapi.String(mapi.PidTagAddressType, "SMTP"))}, errors.New("damaged")
	}))
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, class))
	return m
}

// A table that fails to load still says what it gave, and the writers that go
// on an error stop at it.
func TestRecipientsIncompleteOnLoadError(t *testing.T) {
	m := shortOfRecipients("IPM.Note")
	if !m.RecipientsIncomplete() {
		t.Error("not said")
	}
	if !lost(defectsAsLosses(m), mapi.DefectRecipientsIncomplete) {
		t.Error(m.Defects())
	}
	// Composing and converting stop at the error.
	if _, err := compose.ReplyAll(m); err == nil {
		t.Error("a reply to all without an error")
	}
}

func hasDefect(list []item.Defect, code item.Code) bool {
	return slices.ContainsFunc(list, func(d item.Defect) bool { return d.Code == code })
}

func defectsAsLosses(m *mapi.Message) (out item.LossReport) {
	for _, d := range m.Defects() {
		out = append(out, item.Loss{Code: d.Code})
	}
	return out
}

// cutTable is a TNEF stream that ends inside the second of two recipient rows.
func cutTable(t *testing.T, class string) *mapi.Message {
	t.Helper()
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, class))
	for _, a := range []string{"ann@example.org", "bob@example.org"} {
		m.AddRecipient(mapi.NewRecipient(
			mapi.Int32(mapi.PidTagRecipientType, int32(mapi.RecipientTo)),
			mapi.String(mapi.PidTagEmailAddress, a),
			mapi.String(mapi.PidTagAddressType, "SMTP")))
	}
	var b bytes.Buffer
	if _, err := tnef.Write(&b, m); err != nil {
		t.Fatal(err)
	}
	f, err := tnef.Parse(b.Bytes()[:bytes.Index(b.Bytes(), []byte("b\x00o\x00b\x00"))])
	if err != nil {
		t.Fatal(err)
	}
	return f.Message()
}

func TestRecipientsLostAreReported(t *testing.T) {
	const code = mapi.DefectRecipientsIncomplete
	check := func(name string, report item.LossReport, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(name, err)
		}
		if !lost(report, code) {
			t.Error(name, report)
		}
	}
	_, report, err := convert.ToMIME(cutTable(t, "IPM.Note"))
	check("MIME", report, err)
	_, report, err = convert.ToMIME(cutTable(t, "IPM.Note"), convert.WithTNEFMessage())
	check("MIME with TNEF", report, err)
	_, report, err = convert.ToICalendar(cutTable(t, "IPM.Appointment"))
	check("appointment", report, err)
	_, report, err = convert.ToICalendar(cutTable(t, "IPM.Task"))
	check("task", report, err)
	report, err = msg.Write(io.Discard, cutTable(t, "IPM.Note"))
	check("MSG", report, err)
	report, err = tnef.Write(io.Discard, cutTable(t, "IPM.Note"))
	check("TNEF", report, err)

	// An attached message is reported too, and is not the outer one's loss.
	outer := mapi.NewMessage()
	outer.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
	a := mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachEmbeddedMessage)))
	a.SetMessage(cutTable(t, "IPM.Note"))
	outer.AddAttachment(a)
	if outer.RecipientsIncomplete() {
		t.Error("the outer message lost nothing")
	}
	_, report, err = convert.ToMIME(outer)
	check("attached", report, err)

	// A winmail.dat whose message names no recipients of its own.
	var stream bytes.Buffer
	source := mapi.NewMessage()
	for _, a := range []string{"ann@example.org", "bob@example.org"} {
		source.AddRecipient(mapi.NewRecipient(mapi.Int32(mapi.PidTagRecipientType, int32(mapi.RecipientTo)),
			mapi.String(mapi.PidTagEmailAddress, a)))
	}
	stream.Reset()
	if _, err := tnef.Write(&stream, source); err != nil {
		t.Fatal(err)
	}
	part, err := eml.NewPart("application/ms-tnef; name=winmail.dat", item.Bytes(oneRowFewer(t, stream.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	_, report, err = convert.FromMIME(eml.NewMessage(part))
	check("winmail.dat", report, err)

	// A MIME header cut by a limit.
	long, err := eml.Parse([]byte("To: ann@example.org, bob@example.org\r\n\r\nx\r\n"), eml.WithLimits(eml.Limits{MaxHeaderFieldBytes: 16}))
	if err != nil {
		t.Fatal(err)
	}
	_, report, err = convert.FromMIME(long)
	check("MIME header", report, err)

	// A PST takes what there is, and says so; it does not replace a stored
	// message with it.
	file, err := os.Create(filepath.Join(t.TempDir(), "out.pst"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	b, err := pst.NewBuilder(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.IPMSubtree().AddMessage(cutTable(t, "IPM.Note")); err != nil {
		t.Fatal(err)
	}
	if !hasDefect(b.Defects(), code) {
		t.Error("PST", b.Defects())
	}
	id, err := b.IPMSubtree().AddMessage(mapi.NewMessage())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	// An editor has the file to itself.
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	e, err := pst.OpenEditor(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.ReplaceMessage(id, cutTable(t, "IPM.Note")); !errors.Is(err, pst.ErrLossy) {
		t.Error("replaced with a message short of recipients:", err)
	}
}

// oneRowFewer counts one recipient row less than the stream holds, and keeps
// the checksum of the attribute right.
func oneRowFewer(t *testing.T, data []byte) []byte {
	t.Helper()
	out := bytes.Clone(data)
	for at, n := 6, 0; at+9 <= len(out); at += 9 + n + 2 {
		n = int(binary.LittleEndian.Uint32(out[at+5:]))
		if tnef.AttributeID(binary.LittleEndian.Uint32(out[at+1:])) != tnef.AttRecipTable {
			continue
		}
		rows := out[at+9 : at+9+n]
		binary.LittleEndian.PutUint32(rows, binary.LittleEndian.Uint32(rows)-1)
		sum := uint16(0)
		for _, b := range rows {
			sum += uint16(b)
		}
		binary.LittleEndian.PutUint16(out[at+9+n:], sum)
		return out
	}
	t.Fatal("no recipient table")
	return nil
}
