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
