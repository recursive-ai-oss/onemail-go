package item

import (
	"encoding/base64"
	"strings"
)

// String returns the address as RFC 5322 section 3.4 writes a mailbox:
// "addr", or "Name <addr>" with the name quoted where its characters call for
// it. Characters beyond ASCII are kept as they are (RFC 6532), so the result
// is for showing and for text that takes UTF-8; [eml.Header.SetAddresses]
// writes a header field, with encoded words. Control characters are written as
// spaces, so the result is always one line. X500 is not part of it, and the
// zero Address is "".
func (a Address) String() string {
	name, addr := oneLine(a.Name), oneLine(a.Addr)
	if name == "" {
		return addr
	}
	switch {
	case strings.Contains(name, "=?"):
		// Mail software decodes what is shaped like an encoded word, quoted or
		// not, so such a name is encoded to read back as it is (RFC 2047).
		name = "=?utf-8?b?" + base64.StdEncoding.EncodeToString([]byte(name)) + "?="
	case !plainPhrase(name):
		name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
	}
	return name + " <" + addr + ">"
}

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r <= 0x9f || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, s)
}

// plainPhrase reports a display name that reads back as it is without quotes:
// words of atext (RFC 5322 section 3.2.3) with single spaces between.
func plainPhrase(s string) bool {
	if s[0] == ' ' || s[len(s)-1] == ' ' || strings.Contains(s, "  ") {
		return false
	}
	return !strings.ContainsAny(s, `()<>[]:;@\,."`)
}
