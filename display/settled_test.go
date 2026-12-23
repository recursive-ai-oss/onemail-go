package display

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onehtml"
)

// node is one node of a generated body: an element, or text when name is empty.
type node struct {
	name, attr, text string
	kids             []*node
}

var (
	allNames = func() []string {
		var names []string
		for name := range keptElements {
			names = append(names, name)
		}
		slices.Sort(names)
		return names
	}()
	// The names that decide the shape of a tree, drawn more often.
	shapers = strings.Fields(`p p div a a li li ul ol dl dd dt h1 h2 table table table caption colgroup col thead
		tbody tbody tfoot tr tr td td th pre b b i span hr br img source picture ruby rt rp blockquote summary details`)
	texts  = []string{"x", " ", "  ", "\n", "\n\n", "\t", "\nx", "x\n", "&amp;", "&lt;p&gt;", "&nbsp;", "é", "\u2028"}
	tables = map[string][]string{
		"table": {"caption", "colgroup", "thead", "tbody", "tfoot"}, "thead": {"tr"}, "tbody": {"tr"}, "tfoot": {"tr"},
		"tr": {"td", "th"}, "colgroup": {"col"},
	}
)

// tree makes the children of an element of the given name. Most choices follow
// the table rules, so that many whole trees are ones settled accepts.
func tree(r *rand.Rand, parent string, depth int, budget *int) []*node {
	var out []*node
	for *budget > 0 && r.IntN(3+depth/2) != 0 {
		*budget--
		allowed := tables[parent]
		if r.IntN(4) == 0 {
			t := texts[r.IntN(len(texts))]
			if allowed != nil && r.IntN(20) != 0 {
				t = []string{" ", "\n", "\t"}[r.IntN(3)]
			}
			out = append(out, &node{text: t})
			continue
		}
		var name string
		switch {
		case allowed != nil && r.IntN(20) != 0:
			name = allowed[r.IntN(len(allowed))]
		case r.IntN(5) == 0:
			name = allNames[r.IntN(len(allNames))]
		default:
			name = shapers[r.IntN(len(shapers))]
		}
		n := &node{name: name}
		if r.IntN(5) == 0 {
			n.attr = []string{`title="a&gt;b"`, `title="&quot;&lt;/div&gt;"`, `lang="en"`, `class="om-omx"`, `title="x` + "\n" + `y"`}[r.IntN(5)]
		}
		if !voidElements[name] {
			n.kids = tree(r, name, depth+1, budget)
		}
		out = append(out, n)
	}
	return out
}

func write(b *strings.Builder, nodes []*node) {
	for _, n := range nodes {
		if n.name == "" {
			b.WriteString(n.text)
			continue
		}
		b.WriteString("<" + n.name)
		if n.attr != "" {
			b.WriteString(" " + n.attr)
		}
		b.WriteString(">")
		if !voidElements[n.name] {
			write(b, n.kids)
			b.WriteString("</" + n.name + ">")
		}
	}
}

var unescape = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&nbsp;", "\u00a0")

// intended is the tree the writer of the markup had in mind.
func intended(b *strings.Builder, nodes []*node, pre bool) {
	text := ""
	flush := func() {
		if pre {
			// A line feed right after the start tag is not part of the text.
			text = strings.TrimPrefix(text, "\n")
			pre = false
		}
		if text != "" {
			b.WriteString("'" + unescape.Replace(text) + "'")
		}
		text = ""
	}
	for _, n := range nodes {
		if n.name == "" {
			text += n.text
			continue
		}
		flush()
		b.WriteString("(" + n.name)
		if name, value, ok := strings.Cut(n.attr, "="); ok {
			b.WriteString(" " + name + "=" + unescape.Replace(strings.Trim(value, `"`)))
		}
		intended(b, n.kids, n.name == "pre")
		b.WriteString(")")
	}
	flush()
}

// parsed is what the parser made of a node's children.
func parsed(b *strings.Builder, n onehtml.Node) {
	text := ""
	for c := n.FirstChild(); c.Valid(); c = c.NextSibling() {
		if c.Kind() == onehtml.TextNode {
			text += c.Data()
			continue
		}
		if text != "" {
			b.WriteString("'" + text + "'")
			text = ""
		}
		if c.Kind() != onehtml.ElementNode || c.Namespace() != onehtml.HTML {
			b.WriteString("(?)")
			continue
		}
		b.WriteString("(" + c.Name())
		for a := range c.Attrs() {
			b.WriteString(" " + a.Name() + "=" + a.Value())
		}
		parsed(b, c)
		b.WriteString(")")
	}
	if text != "" {
		b.WriteString("'" + text + "'")
	}
}

// checkSettled reports whether settled accepts the markup of the nodes, and
// when it does, fails unless a real parse, with and without a doctype, gives
// those nodes back and the full path would leave the markup as it is.
func checkSettled(t testing.TB, nodes []*node) bool {
	t.Helper()
	var body, want strings.Builder
	write(&body, nodes)
	css := []byte(".omx p{color:red}")
	if !settled(css, []byte(body.String())) {
		return false
	}
	s := &sanitizer{css: css, out: []byte(body.String())}
	html := s.assemble()
	intended(&want, nodes, false)
	for _, doctype := range []string{"", "<!DOCTYPE html>"} {
		doc, err := onehtml.ParseBytes([]byte(doctype+html), onehtml.WithEncoding("utf-8"), onehtml.WithScripting(true))
		if err != nil {
			t.Fatalf("%v: %q", err, html)
		}
		var message onehtml.Node
		divs := 0
		for n := range doc.Root().Descendants() {
			if c, _ := n.Get("class"); c == scopeClass && n.Parent().ClassName() == boxClass && n.Parent().Parent().Is("body") {
				message = n
				divs++
			}
		}
		if divs != 1 {
			t.Fatalf("%d boxes: %q", divs, html)
		}
		var got strings.Builder
		parsed(&got, message)
		if got.String() != want.String() {
			t.Fatalf("doctype %q: markup %q\ngot  %q\nwant %q", doctype, body.String(), got.String(), want.String())
		}
		if next, inside, ok := reserialize(doctype, html); !ok || !inside || next != html {
			t.Fatalf("the full path would change %q to %q (inside %v, ok %v)", html, next, inside, ok)
		}
	}
	return true
}

func TestSettled(t *testing.T) {
	accepted := 0
	n := 100_000
	if testing.Short() {
		n = 10_000
	}
	for i := range n {
		budget := 3 + i%40
		if checkSettled(t, tree(rand.New(rand.NewPCG(uint64(i), 1)), "div", 0, &budget)) {
			accepted++
		}
	}
	t.Logf("%d of %d accepted", accepted, n)
	if accepted < n/5 {
		t.Errorf("only %d of %d accepted: the comparison says little", accepted, n)
	}
}

// Every pair and triple of elements, so that no rule rests on chance.
func TestSettledNesting(t *testing.T) {
	leaf := []*node{{text: "x"}, {name: "br"}}
	wrap := func(name string, kids []*node) []*node {
		if voidElements[name] {
			return []*node{{name: name}}
		}
		return []*node{{name: name, kids: kids}}
	}
	// What an element needs around it to be where it may be.
	around := func(kids []*node) []*node {
		switch kids[0].name {
		case "caption", "colgroup", "thead", "tbody", "tfoot":
			return wrap("table", kids)
		case "tr":
			return wrap("table", wrap("tbody", kids))
		case "td", "th":
			return wrap("table", wrap("tbody", wrap("tr", kids)))
		case "col":
			return wrap("table", wrap("colgroup", kids))
		}
		return kids
	}
	between := strings.Fields("span div p a b li ul dl dd table td caption h1 blockquote pre")
	if testing.Short() {
		between = between[:0]
	}
	for _, outer := range allNames {
		for _, inner := range allNames {
			checkSettled(t, around(wrap(outer, wrap(inner, leaf))))
			checkSettled(t, around(wrap(outer, around(wrap(inner, leaf)))))
			checkSettled(t, around(wrap(outer, []*node{{text: "a"}, wrap(inner, leaf)[0], {text: "b"}, wrap(inner, leaf)[0]})))
			for _, mid := range between {
				checkSettled(t, around(wrap(outer, around(wrap(mid, around(wrap(inner, leaf)))))))
			}
		}
	}
}

// The markup the full path would change must not be let through.
func TestSettledRefuses(t *testing.T) {
	for _, body := range []string{
		"<p><div></div></p>", "<p><table></table></p>", "<p><span><hr></span></p>", "<h1><h2></h2></h1>",
		"<li><div><li></li></div></li>", "<dd><dt></dt></dd>", "<a><table><tbody><tr><td><a></a></td></tr></tbody></table></a>",
		"<ruby><rt></rt></ruby>", "<table>x</table>", "<table><tr></tr></table>", "<table><tbody><tr>&nbsp;</tr></tbody></table>",
		"<td></td>", "<col>", "<pre>\nx</pre>", "<div>", "</div>", "<b><i></b></i>", "<form></form>", "<svg></svg>",
		`<div title="x></div>`,
	} {
		if settled(nil, []byte(body)) {
			t.Errorf("accepted %q", body)
		}
	}
	if settled([]byte("a{}</style>"), nil) {
		t.Error("accepted a style sheet with <")
	}
}

// An ordinary message must take the short path, or it is of no use.
func TestSettledOrdinary(t *testing.T) {
	body := `<table width="600"> <tbody> <tr> <td style="padding:8px"><h2>a</h2><p class="om-x">b <a href="https://example.org/">c</a></p>` +
		"<ul><li>d</li><li>e</li></ul><pre>\n\nf</pre><img src=\"cid:x\"><br></td></tr></tbody></table>"
	if !settled([]byte(".omx p{color:red}"), []byte(body)) {
		t.Errorf("refused %q", body)
	}
}

// What the parser does with formatting elements depends on how many are open:
// three alike at most are remembered, and each table cell starts a new list.
func TestSettledFormatting(t *testing.T) {
	deep := func(n int, attr func(int) string, inner []*node) []*node {
		for i := range n {
			inner = []*node{{name: []string{"b", "i", "font", "b"}[i%4], attr: attr(i), kids: inner}, {text: "y"}}
		}
		return inner
	}
	same := func(int) string { return "" }
	differing := func(i int) string { return `title="` + strconv.Itoa(i) + `"` }
	cell := []*node{{name: "table", kids: []*node{{name: "tbody", kids: []*node{{name: "tr", kids: []*node{
		{name: "td", kids: deep(6, same, []*node{{text: "x"}})}, {name: "td", kids: []*node{{text: "z"}}}}}}}}}, {text: "w"}}
	for _, nodes := range [][]*node{
		deep(9, same, []*node{{text: "x"}}),
		deep(9, same, cell),
		deep(490, differing, []*node{{text: "x"}}),
		{{name: "a", kids: deep(8, same, cell)}, {name: "a", kids: []*node{{text: "x"}}}},
	} {
		if !checkSettled(t, nodes) {
			t.Error("refused")
		}
	}
	if checkSettled(t, deep(501, same, nil)) {
		t.Error("accepted past the depth limit")
	}
}
