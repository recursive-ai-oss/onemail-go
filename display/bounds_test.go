package display

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/eml"
)

// The parser copies an unclosed formatting element into each paragraph, so its
// attributes must not be read in full for each copy.
func TestTextCopiedAttributes(t *testing.T) {
	rep := strings.Repeat
	for name, html := range map[string]string{
		"style": `<p><font style="` + rep("x:y;", 20_000) + `">` + rep("<p>x", 500),
		"class": `<style>.z{display:none}</style><p><font class="` + rep("a ", 50_000) + `">` + rep("<p>x", 500),
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		r := Text(html)
		runtime.ReadMemStats(&after)
		if n := (after.TotalAlloc - before.TotalAlloc) >> 20; n > 200 {
			t.Errorf("%s: %d MiB allocated for %d KiB of input", name, n, len(html)>>10)
		}
		if r.Truncated || strings.Count(r.Text, "x") != 500 {
			t.Errorf("%s: truncated %v, %d paragraphs", name, r.Truncated, strings.Count(r.Text, "x"))
		}
	}
}

func TestTextByteBudgets(t *testing.T) {
	rep := strings.Repeat
	if r := Text(`<p><font title="` + rep("t", 200_000) + `">` + rep("<p>x", 1000)); !r.Truncated {
		t.Error("200 MB of copied attributes were read")
	}
	var b strings.Builder
	for i := range 20 {
		b.WriteString(`<p style="` + rep("x:y;", 20_000) + "a:" + strconv.Itoa(i) + `">x</p>`)
	}
	if r := Text(b.String()); !r.Truncated || strings.Count(r.Text, "x") != 20 {
		t.Errorf("1.6 MB of different styles: truncated %v", r.Truncated)
	}
}

func TestTextWrappedOutputLimit(t *testing.T) {
	rep := strings.Repeat
	html := rep("<blockquote>", 32) + rep("<ul><li>", 32) + rep("a ", 100_000)
	r := Text(html, WithLineWidth(78), WithTextLimits(Limits{MaxOutput: 10_000}))
	if len(r.Text) > 10_000 || !r.Truncated {
		t.Errorf("%d bytes, truncated %v", len(r.Text), r.Truncated)
	}
	if r := Text("<p>"+rep("y", 1000), WithTextLimits(Limits{MaxOutput: 100})); len(r.Text) != 100 || !r.Truncated {
		t.Errorf("long word: %d bytes, truncated %v", len(r.Text), r.Truncated)
	}
}

func TestOutputLimitIsHeld(t *testing.T) {
	rep := strings.Repeat
	limit := WithLimits(Limits{MaxOutput: 2000})
	for name, html := range map[string]string{
		"text":      "<p>KEEP</p><p>" + rep("&amp;", 10_000),
		"attribute": "<p>KEEP</p><p title='" + rep(`"`, 1500) + "'>x",
	} {
		r := Sanitize(html, limit)
		if len(r.HTML) > 2500 || !r.Truncated || !strings.Contains(r.HTML, "KEEP") {
			t.Errorf("%s: %d bytes, truncated %v", name, len(r.HTML), r.Truncated)
		}
	}
	m, err := eml.Parse([]byte("Content-Type: text/plain\r\n\r\nKEEP\r\n" + rep("http://x.test/ ", 10_000)))
	if err != nil {
		t.Fatal(err)
	}
	v, err := Render(m, limit, WithoutHeader())
	if err != nil {
		t.Fatal(err)
	}
	if len(v.HTML) > 3000 || !v.Truncated || !strings.Contains(v.HTML, "KEEP") || !strings.Contains(v.HTML, "x.test") {
		t.Errorf("text body: %d bytes, truncated %v", len(v.HTML), v.Truncated)
	}
}

// hiding holds a direction override, a zero width space, an isolate, a soft
// hyphen and a filler that shows as nothing.
const hiding = "\u202e\u200b\u2066\u00ad\u3164"

const encoded = "%E2%80%AE%E2%80%8B%E2%81%A6%C2%AD%E3%85%A4"

func TestAddressesShowDisguisingCharacters(t *testing.T) {
	check := func(where, got, want string) {
		t.Helper()
		if !strings.Contains(got, want) || strings.ContainsAny(got, hiding) {
			t.Errorf("%s: %q does not hold %q", where, got, want)
		}
	}
	c, err := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\nDTSTART:20270101T100000Z\r\n" +
		"ORGANIZER:mailto:a" + hiding + "b@x.test\r\nATTENDEE:mailto:c" + hiding + "d@x.test\r\n" +
		"URL:https://" + hiding + "@x.test/p\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	card := CalendarCards(c)[0]
	for where, got := range map[string]string{"card HTML": card.HTML(true), "card text": card.Text()} {
		check(where, got, "https://"+encoded+"@x.test/p")
		check(where, got, "a"+encoded+"b@x.test")
		check(where, got, "c"+encoded+"d@x.test")
	}
	href := "https://" + hiding + "@x.test/p"
	check("Text", Text(`<a href="`+href+`">bank.test</a>`).Text, "bank.test <https://"+encoded+"@x.test/p>")
	check("Text footnote", Text(`<a href="`+href+`">bank.test</a>`, WithLinkStyle(LinkFootnotes)).Text, "[1] https://"+encoded)
	check("Text, other scheme", Text(`<a href="ftp://a/`+hiding+`txt.exe">f</a>`).Text, "<ftp://a/"+encoded+"txt.exe>")
	from := FromText("ftp://a/"+hiding+"txt.exe", Fragment()).HTML
	if !strings.Contains(from, ">ftp://a/"+encoded+"txt.exe</a>") {
		t.Errorf("FromText: %q", from)
	}
	m, err := eml.Parse([]byte("From: <a" + hiding + "b@x.test>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nhttps://x.test/" + hiding + "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := Render(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.HTML, ">https://x.test/"+encoded+"</a>") || !strings.Contains(v.HTML, "a"+encoded+"b@x.test") {
		t.Errorf("Render: %q", v.HTML)
	}
}

func TestApplicationSchemesNeedNaming(t *testing.T) {
	for _, u := range []string{"ms-word:ofe|u|http://evil.test/a.docm", "ms-appinstaller:?source=x", "vscode://x/y"} {
		policy := WithPolicy(func(Request) Decision { return Rewrite(u) })
		resolver := WithResolver(func(Reference) (string, bool) { return u, true })
		const html = `<a href="http://x.test/">l</a><img src="cid:i">`
		if r := Sanitize(html, policy, resolver); strings.Contains(r.HTML, "href") || strings.Contains(r.HTML, "src=") {
			t.Errorf("%s was accepted: %s", u, r.HTML)
		}
	}
	named := AllowSchemes("MyApp:", "javascript", "file")
	for u, want := range map[string]bool{"myapp:1": true, "/relative": true, "other:1": false, "javascript:x": false, "file:///x": false} {
		resolver := WithResolver(func(Reference) (string, bool) { return u, true })
		if got := strings.Contains(Sanitize(`<img src="cid:i">`, resolver, named).HTML, "src="); got != want {
			t.Errorf("%s: accepted %v", u, got)
		}
		if strings.Contains(Sanitize(`<img src="cid:i">`, resolver, named, WebURLsOnly()).HTML, "src=") {
			t.Errorf("%s: accepted with WebURLsOnly", u)
		}
	}
}

func TestBareFragmentStaysInTheMessage(t *testing.T) {
	if r := Sanitize(`<a href="#">top</a>`); !strings.Contains(r.HTML, `href="#om-"`) || strings.Contains(r.HTML, "target") {
		t.Error(r.HTML)
	}
}
