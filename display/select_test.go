package display

import (
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// outlookItem is a message with the properties that decide between bodies. Its
// rich text is stored uncompressed (MS-OXRTFCP section 2.1.3).
func outlookItem(text, html, rich string, props ...mapi.Property) *mapi.Message {
	m := mapi.NewMessage()
	if text != "" {
		m.Props.Set(mapi.String(mapi.PidTagBody, text))
	}
	if html != "" {
		m.Props.Set(mapi.Binary(mapi.PidTagHtml, []byte(html)))
		m.Props.Set(mapi.Int32(mapi.PidTagInternetCodepage, 65001))
	}
	if rich != "" {
		n := len(rich)
		raw := []byte{byte(n + 12), byte((n + 12) >> 8), 0, 0, byte(n), byte(n >> 8), 0, 0, 'M', 'E', 'L', 'A', 0, 0, 0, 0}
		m.Props.Set(mapi.Binary(mapi.PidTagRtfCompressed, append(raw, rich...)))
	}
	for _, p := range props {
		m.Props.Set(p)
	}
	return m
}

func TestSelect(t *testing.T) {
	const wrapped = `{\rtf1\ansi\fromtext \pard Newer words\par}`
	const authored = `{\rtf1\ansi \pard Only \b rich\b0  words\par}`
	message := func(s string) item.Item {
		m, err := eml.Parse([]byte(strings.ReplaceAll(s, "\n", "\r\n")))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	two := func(first, second string) item.Item {
		return message("Content-Type: multipart/alternative; boundary=b\n\n--b\n" + first + "\n--b\n" + second + "\n--b--\n")
	}
	plain := "Content-Type: text/plain\n\nplain"
	rich := "Content-Type: text/html\n\n<p>rich</p>"
	for name, c := range map[string]struct {
		it      item.Item
		reason  Reason
		origin  Origin
		has     string
		defects []item.Code
	}{
		"html":   {two(plain, rich), HTMLPreferred, OriginStored, "rich", nil},
		"order":  {two(rich, plain), HTMLPreferred, OriginStored, "rich", []item.Code{DefectAlternativeOrder}},
		"empty":  {two(plain, "Content-Type: text/html\n\n<div> </div>"), EmptyHTML, OriginStored, "plain", []item.Code{DefectEmptyHTML}},
		"flowed": {message("Content-Type: text/plain; format=flowed\n\nplain \nwords\n"), TextOnly, OriginFlowedDecoded, "plain words", nil},
		"native": {outlookItem("plain", "<p>rich</p>", "", mapi.Int32(mapi.PidTagNativeBody, 1)), NativeText, OriginStored, "plain", nil},
		"stale": {outlookItem("Older words", "", wrapped, mapi.Bool(mapi.PidTagRtfInSync, false)), StaleText,
			OriginRTFEncapsulated, "Newer words", []item.Code{DefectStaleText}},
		"in sync":   {outlookItem("Older words", "", wrapped, mapi.Bool(mapi.PidTagRtfInSync, true)), TextOnly, OriginStored, "Older", nil},
		"converted": {outlookItem("Only rich words", "", authored), HTMLPreferred, OriginRTFConverted, "rich", nil},
	} {
		s, err := Select(c.it)
		if err != nil {
			t.Fatal(err)
		}
		var codes []string
		for _, d := range s.Defects {
			codes = append(codes, string(d.Code))
		}
		var want []string
		for _, d := range c.defects {
			want = append(want, string(d))
		}
		if s.Reason != c.reason || s.Body.Origin != c.origin ||
			s.Body.FromRTF != (c.origin == OriginRTFEncapsulated || c.origin == OriginRTFConverted) || !strings.Contains(s.Body.Text, c.has) ||
			strings.Join(codes, " ") != strings.Join(want, " ") {
			t.Errorf("%s: %s from %s, %q, %v", name, s.Reason, s.Body.Origin, s.Body.Text, codes)
		}
	}
	text, _ := AsText(two(rich, "Content-Type: image/png\n\nx"))
	html, _ := AsHTML(message("Content-Type: text/plain\n\na < b"), Fragment())
	if text.Origin != OriginHTMLToText || text.Text != "rich" || html.Origin != OriginTextToHTML || html.Text != "<p>a &lt; b</p>" {
		t.Errorf("made bodies: %s %q, %s %q", text.Origin, text.Text, html.Origin, html.Text)
	}
}

func TestTextSheetsAndLimits(t *testing.T) {
	for html, want := range map[string]string{
		"<style>@media screen{.q{display:none}}</style><p class=q>a</p>b":                "b",
		"<style>@media print{.q{display:none}}</style><p class=q>a</p>":                  "a",
		"<style>div{white-space:pre}</style><div>a   b</div>":                            "a   b",
		"<style>div{white-space:pre}</style><div style='white-space:normal'>a   b</div>": "a b",
	} {
		if got := Text(html).Text; got != want {
			t.Errorf("%s: %q", html, got)
		}
	}
	has := func(defects []item.Defect, code item.Code) bool {
		for _, d := range defects {
			if d.Code == code {
				return true
			}
		}
		return false
	}
	if r := Text("<ul><li>a<ul><li>b</li></ul></li></ul>", WithMaxNesting(1)); !has(r.Defects, DefectNestingTooDeep) {
		t.Error("nesting", r.Defects)
	}
	if r := Text("<table><tr><td>a</td><td>b</td></tr></table>", WithMaxTableCells(1)); r.Text != "a" || !has(r.Defects, DefectTableTooLarge) {
		t.Error("cells", r.Text, r.Defects)
	}
	if r := Text("<pre>a    b</pre>", WithMaxWhitespaceRun(2)); r.Text != "a  b" || !has(r.Defects, DefectWhitespaceBounded) {
		t.Error("spaces", r.Text, r.Defects)
	}
	for i, m := range []Markup{
		FromText(strings.Repeat("&", 2000), Fragment(), WithFromTextLimits(Limits{MaxOutput: 300})),
		FromText(strings.Repeat("word\n", 400), Fragment(), WithFromTextLimits(Limits{MaxOutput: 300})),
		FromText(strings.Repeat("www.a.test ", 400), Fragment(), WithFromTextLimits(Limits{MaxOutput: 300})),
	} {
		if len(m.HTML) > 320 || !m.Truncated || !has(m.Defects, DefectOutputTruncated) || !strings.HasSuffix(m.HTML, "</p>") {
			t.Error("output limit "+strconv.Itoa(i), len(m.HTML), m.HTML[max(0, len(m.HTML)-40):])
		}
	}
	m := FromText(">>> a\x01\tb www.a.test", Fragment(), WithMaxQuoteDepth(1), WithTabWidth(2), NoLinks())
	if m.HTML != `<blockquote type="cite"><p>a&nbsp;&nbsp;b www.a.test</p></blockquote>` ||
		!has(m.Defects, DefectQuoteDepthCapped) || !has(m.Defects, DefectControlsRemoved) {
		t.Error(m.HTML, m.Defects)
	}
}

// The HTML made from hostile text stays within its limit and always ends well.
func FuzzFromText(f *testing.F) {
	f.Add(">>> a & www.b.test \t\x01", 40)
	f.Fuzz(func(t *testing.T, text string, most int) {
		if most <= 0 || most > 1<<16 {
			return
		}
		m := FromText(text, Fragment(), WithFromTextLimits(Limits{MaxOutput: most}))
		if len(m.HTML) > most+maxQuoteDepth*40+40 {
			t.Errorf("%d bytes for a limit of %d", len(m.HTML), most)
		}
	})
}
