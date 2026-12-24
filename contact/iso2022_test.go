package contact_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onemail/contact"
)

// JIS bytes can be ";" or "\": the value is converted before it is split into
// its fields.
func TestISO2022JPValues(t *testing.T) {
	// U+5C71 U+7530, whose JIS X 0208 bytes are "; 3 E D".
	const name = "\x1b$B;3ED\x1b(B"
	for label, line := range map[string]string{
		"plain":  "N;CHARSET=ISO-2022-JP:" + name + ";Taro\r\nFN;CHARSET=ISO-2022-JP:" + name + "\r\n",
		"quoted": "N;CHARSET=ISO-2022-JP;ENCODING=QUOTED-PRINTABLE:=1B$B;3ED=1B(B;Taro\r\nFN;CHARSET=ISO-2022-JP;QUOTED-PRINTABLE:=1B$B;3ED=1B(B\r\n",
	} {
		file, err := contact.Parse([]byte("BEGIN:VCARD\r\nVERSION:2.1\r\n" + line + "END:VCARD\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		c := file.Cards()[0]
		if n := c.Names()[0]; strings.Join(n.Family, "") != "\u5c71\u7530" || strings.Join(n.Given, "") != "Taro" || c.FormattedName() != "\u5c71\u7530" {
			t.Errorf("%s: %+v %q", label, n, c.FormattedName())
		}
	}
}
