package display

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onehtml"
)

var placementHosts = [][2]string{{"<div>", "</div>"}, {"<span>", "</span>"}, {"<p>", "</p>"}, {"<a href=h>", "</a>"},
	{"<ul><li>", "</li></ul>"}, {"<dl><dd>", "</dd></dl>"}, {"<dl><dt>", "</dt></dl>"}, {"<ruby>", "</ruby>"},
	{"<ruby><rt>", "</rt></ruby>"}, {"<div><ruby><span>", "</span></ruby></div>"}, {"<ul><li><ruby>", "</ruby></li></ul>"},
	{"<dl><dd><ruby>", "</ruby></dd></dl>"}, {"<dl><dt><ruby>", "</ruby></dt></dl>"}, {"<ul><li><ruby><rtc>", "</rtc></ruby></li></ul>"},
	{"<button>", "</button>"}, {"<table><tr><td>", "</td></tr></table>"}, {"<table><caption>", "</caption></table>"},
	{"<h1>", "</h1>"}, {"<label>", "</label>"}, {"<details><summary>", "</summary></details>"}, {"<blockquote>", "</blockquote>"},
	{"<select>", "</select>"}, {"<select><option>", "</option></select>"}, {"<nobr>", "</nobr>"}, {"<form>", "</form>"}}

// TestPlacementGenerated puts the output for generated bodies into host
// elements and looks for anything outside the message's box.
//
// A browser has the last word on how markup is read. To ask one, set
// PLACEMENT_PAGE to a file name, and PLACEMENT_BODIES to the number of bodies
// (400 by default); the test also writes a page that makes the same check in
// the browser:
//
//	PLACEMENT_PAGE=/path/page.html PLACEMENT_BODIES=8000 go test -run PlacementGenerated ./display
//	chrome --headless --dump-dom file:///path/page.html
//
// The last element of what it prints holds {} when everything stayed inside.
func TestPlacementGenerated(t *testing.T) {
	n := 400
	if v, err := strconv.Atoi(os.Getenv("PLACEMENT_BODIES")); err == nil {
		n = v
	}
	// The output is for flow content: directly inside table or tr a browser
	// moves it out of the element, which no markup of ours can prevent.
	hosts := placementHosts
	tags := strings.Fields(`a b i nobr p div span ul ol li dl dd dt ruby rb rt rp rtc table caption colgroup col tbody
		tr td th h1 h2 pre blockquote section button select option form label details summary center font em plaintext
		marquee object template math svg textarea image br hr`)
	r := rand.New(rand.NewPCG(1, 2))
	var cases [][2]string
	for range n {
		var b strings.Builder
		for i := range 2 + r.IntN(9) {
			tag := tags[r.IntN(len(tags))]
			switch r.IntN(5) {
			case 0:
				b.WriteString("</" + tag + ">")
			case 1:
				b.WriteByte('A' + byte(i))
			default:
				if tag == "a" {
					tag = "a href=#x"
				}
				b.WriteString("<" + tag + ">" + string(rune('A'+i)))
			}
		}
		body := b.String()
		cases = append(cases, [2]string{body, Sanitize(body).HTML})
	}
	if file := os.Getenv("PLACEMENT_PAGE"); file != "" {
		c, _ := json.Marshal(cases)
		h, _ := json.Marshal(hosts)
		// encoding/json writes "<" as an escape, so the data cannot end the script.
		if err := os.WriteFile(file, []byte("<!DOCTYPE html><body><pre id=o></pre><script>const cases="+string(c)+
			",hosts="+string(h)+";"+browserCheck+"</script>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bad := 0
	for _, c := range cases {
		for _, h := range hosts {
			doc, err := onehtml.ParseBytes([]byte("<!DOCTYPE html><body>"+h[0]+c[1]+h[1]), onehtml.WithEncoding("utf-8"))
			if err != nil {
				t.Fatal(err)
			}
			for node := range doc.Root().Descendants() {
				if node.Kind() == onehtml.TextNode && strings.TrimSpace(node.Data()) != "" && !node.Parent().Is("style") && !inTheBox(node) {
					if bad++; bad < 10 {
						t.Errorf("%q in %s: %q is outside the box", c[0], h[0], node.Data())
					}
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d escapes in %d bodies and %d hosts", bad, len(cases), len(hosts))
	}
}

// browserCheck counts, per host element, the outputs that leave text or an
// element outside the box.
const browserCheck = `
const found={},parser=new DOMParser();
for(const [open,close] of hosts){
 for(const [body,html] of cases){
  const d=parser.parseFromString('<!DOCTYPE html><body>'+open+html+close,'text/html');
  let bad=d.querySelector('.omx-box')?null:'no box';
  const w=d.createTreeWalker(d.body,NodeFilter.SHOW_TEXT);
  while(!bad&&w.nextNode()){const t=w.currentNode;if(t.data.trim()&&t.parentElement.tagName!='STYLE'&&!t.parentElement.closest('.omx-box'))bad='text '+t.data}
  for(const e of d.body.querySelectorAll('*'))if(!bad&&e.tagName!='STYLE'&&!e.closest('.omx-box')&&!e.querySelector('.omx-box')&&!open.includes('<'+e.tagName.toLowerCase()))bad='element '+e.tagName;
  if(bad){const f=found[open]??={count:0,first:[]};f.count++;if(f.first.length<3)f.first.push([body,bad])}
 }
}
document.getElementById('o').textContent=JSON.stringify(found);
document.querySelector('script').remove();
`

// aroundAndIn writes what a document holds outside the message's box, and what
// it holds inside.
func aroundAndIn(t testing.TB, src string) (around, in string) {
	t.Helper()
	doc, err := onehtml.ParseBytes([]byte("<!DOCTYPE html><body>"+src), onehtml.WithEncoding("utf-8"))
	if err != nil {
		t.Fatal(err)
	}
	var outside, inside strings.Builder
	var write func(b *strings.Builder, n onehtml.Node)
	write = func(b *strings.Builder, n onehtml.Node) {
		text := ""
		flush := func() {
			if text != "" {
				b.WriteString(strconv.Quote(text))
				text = ""
			}
		}
		for c := n.FirstChild(); c.Valid(); c = c.NextSibling() {
			if c.Kind() == onehtml.TextNode {
				text += c.Data()
				continue
			}
			if c.Kind() != onehtml.ElementNode {
				continue
			}
			flush()
			b.WriteString("(" + c.Name())
			for a := range c.Attrs() {
				b.WriteString(" " + a.Name() + "=" + strconv.Quote(a.Value()))
			}
			if class, _ := c.Get("class"); class == boxClass && b == &outside {
				write(&inside, c)
			} else {
				write(b, c)
			}
			b.WriteString(")")
		}
		flush()
	}
	for n := range doc.Root().Descendants() {
		if n.Is("body") {
			write(&outside, n)
		}
	}
	return outside.String(), inside.String()
}

// FuzzPlacement puts the output for a body into host elements: the body changes
// nothing around its box, and reads inside it as it does on its own.
func FuzzPlacement(f *testing.F) {
	for _, body := range []string{`<li>A</li>B`, `<dd>A<dt>B`, `<ruby>A<rp>(<rt>B</ruby>C`, `<p>A<rt>B</p>C`,
		`<a href=#x><li>A</a>B`, `<table><caption><li>A<tr><td><dd>B`, `<b><b><b><div>A</b>B`, `<h1>A<h2>B`,
		`<pre>\n\nA</pre>`, `<ul><li><p><address><div></address>A`, `<button><div><li></li></div></button></li>A`} {
		for host := range placementHosts {
			f.Add(body, byte(host))
		}
	}
	f.Fuzz(func(t *testing.T, body string, host byte) {
		h := placementHosts[int(host)%len(placementHosts)]
		// Directly inside select a browser drops the markup itself, and a link
		// holds no links: the output is for flow content.
		if strings.HasPrefix(h[0], "<select>") || strings.HasPrefix(h[0], "<a ") {
			return
		}
		out := Sanitize(body, WithLimits(Limits{MaxInput: 4_000, MaxOutput: 1 << 16})).HTML
		const empty = `<style></style><div class="omx-box"><div class="omx"></div></div>`
		wantAround, _ := aroundAndIn(t, h[0]+empty+h[1])
		_, wantIn := aroundAndIn(t, out)
		around, in := aroundAndIn(t, h[0]+out+h[1])
		// The style sheet is the message's own and is not compared.
		around, wantAround = withoutSheet(around), withoutSheet(wantAround)
		if around != wantAround || in != wantIn {
			t.Fatalf("%q in %s:\naround %s\nwant   %s\ninside %s\nwant   %s", body, h[0], around, wantAround, in, wantIn)
		}
	})
}

func withoutSheet(s string) string {
	a := strings.Index(s, "(style")
	b := strings.Index(s, "(div class=\"omx-box\"")
	if a < 0 || b < a {
		return s
	}
	return s[:a] + s[b:]
}
