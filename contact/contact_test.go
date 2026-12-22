package contact_test

import (
	"testing"

	"recursiveai.org/go/onemail/contact"
	"recursiveai.org/go/onemail/item"
)

func TestItemView(t *testing.T) {
	f, _ := contact.Parse([]byte("BEGIN:VCARD\r\nVERSION:2.1\r\nFN:Ann\r\nNOTE:n\\;m\r\nPHOTO;ENCODING=BASE64;TYPE=JPEG:aGk=\r\nREV:20260101T000000Z\r\nEND:VCARD\r\n"))
	var it item.Item = f.Cards()[0]
	subject, _ := it.Subject()
	body, _ := it.TextBody()
	text, _ := body.Text()
	a, _ := it.Attachments()
	if _, ok := it.Sent(); !ok || it.Kind() != item.KindContact || subject != "Ann" || text != "n;m" || len(a) != 1 || a[0].ContentType != "image/jpeg" {
		t.Errorf("unexpected view: %v %q %q %v", it.Kind(), subject, text, a)
	}
}

func TestDataURI(t *testing.T) {
	f, _ := contact.Parse([]byte("BEGIN:VCARD\r\nVERSION:4.0\r\nPHOTO:data:text/plain,a%20b\r\nPHOTO:data:,%2\r\nEND:VCARD\r\n"))
	p := f.Cards()[0].Photos()
	if string(p[0].Data) != "a b" || p[0].MediaType != "text/plain" || p[1].Data != nil {
		t.Errorf("%q %q %q", p[0].Data, p[0].MediaType, p[1].Data)
	}
}
