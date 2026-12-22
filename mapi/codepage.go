package mapi

import "recursiveai.org/go/onemail/charset"

// CodePageSource says which rule gave the code page of an object's 8-bit
// strings.
type CodePageSource uint8

// The sources, in the order they are tried.
const (
	// CodePageDeclared: the container or the caller states it.
	CodePageDeclared CodePageSource = iota + 1
	// CodePageMessage: PidTagMessageCodepage.
	CodePageMessage
	// CodePageLocale: the ANSI code page of PidTagMessageLocaleId.
	CodePageLocale
	// CodePageInternet: PidTagInternetCodepage, unless it names a Unicode form.
	CodePageInternet
	// CodePageEnclosing: the answer of the object that holds this one.
	CodePageEnclosing
	// CodePageDefault: nothing says, so it is 1252.
	CodePageDefault
)

var codePageSources = [...]string{"unknown", "declared", "message-codepage", "locale-id",
	"internet-codepage", "enclosing", "default"}

// String returns a lower-case name such as "locale-id".
func (s CodePageSource) String() string {
	if int(s) >= len(codePageSources) {
		return codePageSources[0]
	}
	return codePageSources[s]
}

const defaultCodePage = 1252

// IsUnicodeCodePage reports whether the Windows code page number names a
// Unicode encoding form: UTF-7, UTF-8, UTF-16 or UTF-32.
func IsUnicodeCodePage(n int) bool {
	switch n {
	case 1200, 1201, 12000, 12001, 65000, 65001:
		return true
	}
	return false
}

// The ANSI code pages of the locales whose language alone does not decide it
// (MS-LCID; Windows code page assignments).
var localePages = map[uint16]int{
	0x0404: 950, 0x0C04: 950, 0x1404: 950, // Chinese: Taiwan, Hong Kong, Macao
	0x0804: 936, 0x1004: 936, 0x0004: 936, 0x7804: 936, 0x7C04: 950,
	0x042C: 1254, 0x082C: 1251, // Azerbaijani: Latin, Cyrillic
	0x0443: 1254, 0x0843: 1251, // Uzbek: Latin, Cyrillic
	0x041A: 1250, 0x101A: 1250, 0x081A: 1250, 0x181A: 1250, 0x241A: 1250, 0x2C1A: 1250, 0x141A: 1250, // Latin script
	0x0C1A: 1251, 0x1C1A: 1251, 0x281A: 1251, 0x301A: 1251, 0x201A: 1251, // Cyrillic script
}

// The ANSI code pages by primary language.
var languagePages = map[uint16]int{
	0x01: 1256, 0x02: 1251, 0x03: 1252, 0x04: 936, 0x05: 1250, 0x06: 1252, 0x07: 1252, 0x08: 1253,
	0x09: 1252, 0x0A: 1252, 0x0B: 1252, 0x0C: 1252, 0x0D: 1255, 0x0E: 1250, 0x0F: 1252, 0x10: 1252,
	0x11: 932, 0x12: 949, 0x13: 1252, 0x14: 1252, 0x15: 1250, 0x16: 1252, 0x17: 1252, 0x18: 1250,
	0x19: 1251, 0x1A: 1250, 0x1B: 1250, 0x1C: 1250, 0x1D: 1252, 0x1E: 874, 0x1F: 1254, 0x20: 1256,
	0x21: 1252, 0x22: 1251, 0x23: 1251, 0x24: 1250, 0x25: 1257, 0x26: 1257, 0x27: 1257, 0x28: 1251,
	0x29: 1256, 0x2A: 1258, 0x2C: 1254, 0x2D: 1252, 0x2F: 1251, 0x36: 1252, 0x38: 1252, 0x3E: 1252,
	0x3F: 1251, 0x40: 1251, 0x41: 1252, 0x42: 1250, 0x43: 1254, 0x44: 1251, 0x50: 1251, 0x56: 1252,
}

// AnsiCodePage returns the Windows ANSI code page of a locale identifier
// (MS-LCID), or 0 when the locale is unknown or has no ANSI code page. The
// sort order part of the identifier is ignored.
func AnsiCodePage(locale uint32) int {
	lang := uint16(locale)
	if n, ok := localePages[lang]; ok {
		return n
	}
	return languagePages[lang&0x3FF]
}

// lookupCodePage returns the charset of a code page number, and reports false
// when there is none usable for 8-bit strings.
func lookupCodePage(n int) (charset.Encoding, bool) {
	if n == 1200 || n == 1201 || n == 12000 || n == 12001 {
		return charset.Encoding{}, false
	}
	return charset.CodePage(n)
}
