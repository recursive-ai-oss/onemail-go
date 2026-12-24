package charset

import (
	"slices"
	"testing"
)

// Every encoding writes text it can hold so that it reads back the same.
func TestRoundTrip(t *testing.T) {
	texts := map[string]string{
		"utf-8": "café 日本 \U0001F600", "utf-7": "café + - 日本-a\r\n\U0001F600 ~\\", "utf-16le": "a\U0001F600",
		"utf-16be": "a\U0001F600", "utf-32le": "a\U0001F600", "utf-32be": "a\U0001F600", "windows-1252": "café €",
		"iso-8859-1": "café", "cp437": "café ░", "cp852": "łódź", "cp858": "€", "cp864": "a\u066A",
		"shift_jis": "日本", "euc-jp": "日本", "iso-2022-jp": "a日本b\r\n語", "cp50221": "ｱa", "iso-2022-kr": "a한국 b",
		"hz-gb-2312": "a~中文 b", "johab": "한국어 가힣 …伽詰", "gb18030": "中\U0001F600", "big5": "中文",
		"koi8-r": "при", "euc-kr": "한",
	}
	for label, text := range texts {
		e, ok := Lookup(label)
		if !ok {
			t.Errorf("%s: unknown", label)
			continue
		}
		b, issues := e.Encode(text)
		if len(issues) != 0 {
			t.Errorf("%s: encode %v", label, issues)
		}
		if got, issues := e.Decode(b); got != text || len(issues) != 0 {
			t.Errorf("%s: %q decodes to %q %v, want %q", label, b, got, issues, text)
		}
	}
}

func TestEveryByteOfAPCCodePage(t *testing.T) {
	for page := range dosTables {
		e, _ := CodePage(page)
		if page == 866 {
			continue
		}
		for c := range 256 {
			text, issues := e.Decode([]byte{byte(c)})
			if len(issues) != 0 {
				continue
			}
			if b, _ := e.Encode(text); len(b) != 1 {
				t.Fatalf("cp%d byte %#x: %q encodes to %q", page, c, text, b)
			}
		}
	}
}

func TestUnencodable(t *testing.T) {
	for _, label := range []string{"us-ascii", "iso-8859-1", "windows-1251", "cp437", "johab", "iso-2022-jp", "hz"} {
		e, _ := Lookup(label)
		b, issues := e.Encode("a\U0001F600&#1;")
		if got, _ := e.Decode(b); got != "a?&#1;" || len(issues) != 1 || issues[0] != (Issue{Unencodable, 1}) {
			t.Errorf("%s: %q %v", label, b, issues)
		}
	}
}

func TestModifiedUTF7(t *testing.T) {
	for _, text := range []string{"INBOX", "~peter/mail/台北/日本語", "a&b \U0001F600"} {
		if got, issues := DecodeModifiedUTF7(EncodeModifiedUTF7(text)); got != text || issues != nil {
			t.Errorf("%q: %q %v", text, got, issues)
		}
	}
	// RFC 3501 section 5.1.3.
	if got := string(EncodeModifiedUTF7("~peter/mail/台北/日本語")); got != "~peter/mail/&U,BTFw-/&ZeVnLIqe-" {
		t.Error(got)
	}
}

// An issue is placed in the input, however the bytes were regrouped to be
// decoded.
func TestIssueOffsets(t *testing.T) {
	for _, c := range []struct {
		label, in string
		at        int
	}{
		// JIS X 0212, three bytes in EUC for two in the input.
		{"iso-2022-jp-2", "\x1b$(DPPPPB&$(", 10},
		// An escape between two pairs of one set.
		{"iso-2022-jp", "\x1b$B0!\x1b$B))", 8},
	} {
		e, _ := Lookup(c.label)
		_, issues := e.Decode([]byte(c.in))
		if len(issues) == 0 || issues[len(issues)-1].Offset != c.at {
			t.Errorf("%s %q: %v, want offset %d", c.label, c.in, issues, c.at)
		}
	}
	// A run of modified UTF-7 is reported at its "&", closed or not.
	for _, in := range []string{"a&AA-", "a&AA"} {
		if _, issues := DecodeModifiedUTF7([]byte(in)); len(issues) != 1 || issues[0].Offset != 1 {
			t.Errorf("%q: %v", in, issues)
		}
	}
}

func FuzzDecode(f *testing.F) {
	labels := []string{"utf-8", "utf-7", "utf-16le", "utf-32be", "windows-1252", "cp437", "johab", "hz",
		"iso-2022-jp", "iso-2022-jp-2", "cp50222", "iso-2022-kr", "gb18030", "big5", "euc-jp"}
	for i, s := range []string{"+ZeU-x+", "\x1b$BF|\x1b(B\x1b.A\x1bNa", "~{VP~}~\n", "\x84\x41\xd9\x31\xf9\xfe", "\xff\xfe\x00\xd8"} {
		f.Add(uint8(i), []byte(s))
	}
	f.Add(uint8(8), []byte("\x1b$(DPPPPB&$("))
	f.Fuzz(func(t *testing.T, n uint8, b []byte) {
		e, _ := Lookup(labels[int(n)%len(labels)])
		text, issues := e.Decode(b)
		for _, i := range issues {
			if i.Offset < 0 || i.Offset > len(b) {
				t.Fatalf("offset %d of %d", i.Offset, len(b))
			}
		}
		e.Encode(text)
		if again, _ := e.Decode(b); again != text || slices.ContainsFunc(issues, func(i Issue) bool { return i.Kind == 0 }) {
			t.Fatal("not deterministic")
		}
		DecodeModifiedUTF7(b)
	})
}
