package eml_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

func codesOf(d []item.Defect) string {
	var s []string
	for _, x := range d {
		s = append(s, string(x.Code))
	}
	return strings.Join(s, " ")
}

// A report that was written reads back with the same values and no defects.
func TestReportRoundTrip(t *testing.T) {
	original, err := eml.Parse([]byte("From: a@example.com\r\nTo: b@example.net\r\nSubject: hello\r\nMessage-ID: <o@example.com>\r\n\r\nbody\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := eml.RecipientDraft{FinalRecipient: "b+x@example.net", Action: eml.ActionFailed,
		Status: eml.StatusCode{Class: 5, Subject: 1, Detail: 1}, Diagnostic: "550 " + strings.Repeat("no such user ", 12)}.Recipient()
	if err != nil {
		t.Fatal(err)
	}
	for _, headersOnly := range []bool{false, true} {
		status := &eml.DeliveryStatus{Recipients: []eml.RecipientStatus{recipient}}
		if err := status.Message.Add("Reporting-MTA", "dns; mx.example.org"); err != nil {
			t.Fatal(err)
		}
		e, err := (&eml.ReportDraft{Text: "It failed.", Content: status, Original: original, HeadersOnly: headersOnly}).Entity()
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := eml.NewMessage(e).WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(out.String(), "\r\n") {
			if len(line) > 78 {
				t.Errorf("line of %d bytes: %q", len(line), line)
			}
		}
		m, err := eml.Parse(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		r, ok := eml.FindReport(m.Root)
		if !ok || r.Kind != eml.ReportDeliveryStatus || len(r.Defects) != 0 || r.HeadersOnly() != headersOnly {
			t.Fatalf("report %v %+v\n%s", ok, r, out.String())
		}
		d, err := r.DeliveryStatus()
		if err != nil || len(d.Recipients) != 1 || len(d.Defects) != 0 {
			t.Fatalf("status %+v %v", d, err)
		}
		to, _ := d.Recipients[0].FinalRecipient()
		if to.Value != "b+2Bx@example.net" || to.Address() != "b+x@example.net" {
			t.Errorf("recipient %+v", to)
		}
		if diagnostic, _ := d.Recipients[0].DiagnosticCode(); diagnostic.Value != "550 "+strings.TrimSpace(strings.Repeat("no such user ", 12)) {
			t.Errorf("diagnostic %q", diagnostic.Value)
		}
		o, err := r.OriginalMessage()
		if err != nil || o == nil || o.MessageID() != "o@example.com" {
			t.Fatalf("original %v %v", o, err)
		}
		if _, err := r.FeedbackReport(); err != eml.ErrReportKind {
			t.Errorf("feedback: %v", err)
		}
	}
}

func TestReportValuesCannotStartFields(t *testing.T) {
	var b eml.ReportBlock
	for _, v := range []string{"a\r\nX: y", "a\n", "a\x00"} {
		if b.Add("A", v) == nil {
			t.Errorf("%q was accepted", v)
		}
	}
	if b.Add("A: b", "v") == nil {
		t.Error("a name with a colon was accepted")
	}
	// A lone CR that was read is not written.
	fields := eml.ParseReportFields([]byte("A: 1\r2\r\n"))
	if got := string(fields.Blocks[0].Append(nil)); got != "A: 1 2\r\n" {
		t.Errorf("%q", got)
	}
}

func TestReportLimits(t *testing.T) {
	body := []byte(strings.Repeat("a: 1\r\n", 100_001))
	if got := eml.ParseReportFields(body); len(got.Blocks[0]) != 100_000 || codesOf(got.Defects) != "report-limit-exceeded" {
		t.Errorf("%d %s", len(got.Blocks[0]), codesOf(got.Defects))
	}
	if got := eml.ParseReportFields(body, eml.WithLimits(eml.Limits{MaxReportBytes: 12, MaxReportFields: -1})); len(got.Blocks[0]) != 2 {
		t.Errorf("%d", len(got.Blocks[0]))
	}
	// A body with nothing but empty lines makes no blocks.
	if got := eml.ParseReportFields([]byte(strings.Repeat("\n", 1<<20))); len(got.Blocks) != 0 {
		t.Errorf("%d blocks", len(got.Blocks))
	}
}

func FuzzReport(f *testing.F) {
	f.Add([]byte("Reporting-MTA: dns; a\r\n\r\nFinal-Recipient: rfc822; a+2B@b\r\nAction: failed (x)\r\nStatus: 5.1.1\r\n"))
	f.Add([]byte("Disposition: manual-action/mdn-sent-manually; displayed/a,b\r\n\r\nX: \\x{41}\r\n"))
	f.Add([]byte(" \r\n:\r\nA\r : \r\n\t(\r\nSource-IP: ::1\r\nFeedback-Type: abuse"))
	f.Fuzz(func(t *testing.T, body []byte) {
		d := eml.ParseDeliveryStatus(body)
		n := eml.ParseDispositionNotification(body)
		r := eml.ParseFeedbackReport(body)
		for _, recipient := range d.Recipients {
			v, _ := recipient.FinalRecipient()
			v.Address()
			recipient.Status()
			recipient.LastAttemptDate()
		}
		n.Disposition()
		r.ArrivalDate()
		// What is written is read as fields again, as many as there were.
		count := func(blocks []eml.ReportBlock) (n int) {
			for _, b := range blocks {
				n += len(b)
			}
			return n
		}
		before := eml.ParseReportFields(body)
		var written []byte
		for _, b := range before.Blocks {
			written = append(b.Append(written), '\r', '\n')
		}
		if after := eml.ParseReportFields(written); count(after.Blocks) != count(before.Blocks) {
			t.Errorf("%d fields became %d: %q", count(before.Blocks), count(after.Blocks), written)
		}
		n.Body()
		r.Body()
		d.Body()
	})
}
