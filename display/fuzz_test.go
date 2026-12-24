package display

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onehtml"
	"recursiveai.org/go/onehtml/css"
)

// checkOutput parses sanitised HTML again, with and without a doctype, and
// reports anything outside what the sanitiser may write. With allowRemote
// false nothing may be loaded from the network.
func checkOutput(t testing.TB, html string, allowRemote bool) {
	t.Helper()
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf(format+"\noutput: %.2000q", append(args, html)...)
	}
	loads := func(u string) {
		t.Helper()
		// A scheme is the same in any case (RFC 3986 section 3.1).
		scheme, rest := schemeOf(u), ""
		if scheme != "" {
			rest = u[len(scheme)+1:]
		}
		data := scheme == "data" && strings.HasPrefix(rest, "image/")
		remote := (scheme == "http" || scheme == "https") && strings.HasPrefix(rest, "//")
		if !data && !(remote && allowRemote) {
			fail("loads %q", u)
		}
	}
	for _, doctype := range []string{"", "<!DOCTYPE html>"} {
		// Whichever path was taken, parsing and writing again changes nothing.
		if next, inside, ok := reserialize(doctype, html); !ok || !inside || next != html {
			fail("not stable (ok %v, inside %v): %.2000q", ok, inside, next)
		}
		doc, err := onehtml.ParseBytes([]byte(doctype+html), onehtml.WithEncoding("utf-8"),
			onehtml.WithLimits(onehtml.Limits{MaxDepth: -1, MaxNodes: -1, MaxAttributes: -1, MaxTotalAttributes: -1}))
		if err != nil {
			fail("does not parse: %v", err)
		}
		for n := range doc.Root().Descendants() {
			inBox := false
			for a := range n.Ancestors() {
				if c, _ := a.Get("class"); c == "omx" || strings.HasPrefix(c, "omx ") {
					inBox = true
				}
			}
			switch n.Kind() {
			case onehtml.CommentNode:
				fail("comment %q", n.Data())
			case onehtml.TextNode:
				if !inBox && !n.Parent().Is("style") {
					fail("text %q outside the box", n.Data())
				}
			case onehtml.ElementNode:
			default:
				continue
			}
			if n.Kind() != onehtml.ElementNode {
				continue
			}
			name := n.Name()
			class, _ := n.Get("class")
			wrapper := name == "div" && (class == "omx-box" || class == "omx" || strings.HasPrefix(class, "omx "))
			switch {
			case n.Namespace() != onehtml.HTML:
				fail("<%s> is not HTML", name)
			case name == "html" || name == "head" || name == "body":
				continue
			case name == "style":
				checkSheet(t, n.TextContent(), loads)
				continue
			case !keptElements[name]:
				fail("<%s>", name)
			case !inBox && !wrapper:
				fail("<%s> outside the box", name)
			case (name == "rt" || name == "rp") && !within(n, "ruby"):
				fail("<%s> outside ruby", name)
			case itemElement(name) && !walledIn(n):
				fail("<%s> with nothing around it that stops a host's", name)
			}
			for a := range n.Attrs() {
				attr, v := a.Name(), a.Value()
				switch attr {
				case "rel":
					if v != "noopener noreferrer" {
						fail("rel=%q", v)
					}
				case "target":
					if v != "_blank" {
						fail("target=%q", v)
					}
				case "referrerpolicy":
					if v != "no-referrer" {
						fail("referrerpolicy=%q", v)
					}
				case "href":
					ok := name == "a"
					scheme := schemeOf(v)
					if !ok || !(scheme == "http" || scheme == "https" || scheme == "mailto" || scheme == "tel" ||
						strings.HasPrefix(v, "#")) {
						fail("<%s href=%q>", name, v)
					}
				case "src", "background":
					loads(v)
				case "srcset":
					for _, c := range strings.Split(v, ", ") {
						u, _, _ := strings.Cut(c, " ")
						loads(u)
					}
				case "style":
					tree, err := css.ParseBlockContents(v)
					if err != nil {
						fail("style: %v", err)
					}
					for d := range tree.Nodes() {
						checkDeclaration(t, d, loads)
					}
				case "id", "class", "headers":
					// HTML splits these at ASCII white space only: a no-break space is
					// part of a name.
					for _, w := range strings.FieldsFunc(v, func(r rune) bool { return strings.ContainsRune("\t\n\f\r ", r) }) {
						if !wrapper && !strings.HasPrefix(w, "om-") {
							fail("%s %q is not prefixed", attr, w)
						}
					}
				default:
					if shapeOf(name, attr) == 0 {
						fail("<%s %s>", name, attr)
					}
				}
			}
		}
	}
}

func checkDeclaration(t testing.TB, d css.Node, loads func(string)) {
	t.Helper()
	property := d.Name()
	if d.Kind() != css.NodeDeclaration || !properties[property] {
		t.Fatalf("declaration %q", d.Raw())
	}
	stack := slices.Collect(d.Value().All())
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		token := v.Token()
		switch {
		case token.Kind == css.TokenURL:
			loads(token.Value)
		case v.Kind() == css.ValueFunction && token.Value == "url":
			for a := range v.Children().All() {
				if a.Token().Kind == css.TokenString {
					loads(a.Token().Value)
				}
			}
			continue
		case v.Kind() == css.ValueFunction && !functions[token.Value]:
			t.Fatalf("function %q in %q", token.Value, d.Raw())
		case token.Kind == css.TokenBadURL || token.Kind == css.TokenBadString || token.Kind == css.TokenAtKeyword:
			t.Fatalf("token in %q", d.Raw())
		}
		stack = append(stack, slices.Collect(v.Children().All())...)
	}
}

func checkSheet(t testing.TB, text string, loads func(string)) {
	t.Helper()
	if strings.Contains(text, "<") {
		t.Fatalf("style sheet holds <: %q", text)
	}
	tree, err := css.ParseStylesheet(text)
	if err != nil {
		t.Fatalf("style sheet: %v", err)
	}
	stack := slices.Collect(tree.Nodes())
	first := true
	for len(stack) > 0 {
		r := stack[0]
		stack = stack[1:]
		if first {
			first = false // the box rule
			if r.Raw() != boxRule {
				t.Fatalf("first rule %q", r.Raw())
			}
			continue
		}
		switch {
		case r.Kind() == css.NodeAtRule && r.Name() == "media":
			stack = append(stack, slices.Collect(r.Children())...)
		case r.Kind() == css.NodeQualifiedRule:
			for _, sel := range r.Prelude().Split() {
				s := sel.Trim().String()
				if s != ".omx" && !strings.HasPrefix(s, ".omx ") && !strings.HasPrefix(s, ".omx>") &&
					!strings.HasPrefix(s, ".omx.") && !strings.HasPrefix(s, ".omx#") &&
					!strings.HasPrefix(s, ".omx:") && !strings.HasPrefix(s, ".omx[") {
					t.Fatalf("selector %q is not scoped", s)
				}
			}
			for d := range r.Children() {
				checkDeclaration(t, d, loads)
			}
		default:
			t.Fatalf("rule %q", r.Raw())
		}
	}
}

// attacks holds markup written to get past a sanitiser.
var attacks = []string{
	`<script>x()</script><p onclick="x()">t</p>`,
	`<img src=x onerror=x()><a href="javascript:x()">t</a>`,
	`<a href="java&#9;script:x()">t</a><a href="  &#1;javascript:x()">u</a>`,
	`<svg><style><img src=x onerror=x()></style></svg>`,
	`<math><mtext><table><mglyph><style><img src=x onerror=x()>`,
	`<noscript><p title="</noscript><img src=x onerror=x()>">`,
	`<template><img src=x onerror=x()></template>`,
	`<style><!--</style><img src=x onerror=x()>--></style>`,
	`<style>p{font-family:"</style><img src=x onerror=x()>"}</style>`,
	`<style>.a\<b{color:red} p{font-family:'a<\2F style>'} a\3C /style{color:red}</style>`,
	`<style>body ~ p{color:red} html + .x{color:red} :root>p{color:red} .a, p:has(a){color:red}</style>`,
	`<style>@media (max-width:1px){@import url(https://e/x);p{color:red}} @\69mport 'https://e/y';</style>`,
	`<div style="width:expr\65ssion(x());background:u\72l(https://e/a)">t</div>`,
	`<div style="position:fixed;top:0;margin:-999px 0(1)">t</div>`,
	`<li><button><div><li></li></div></button></li><div style="margin-top:-9999px">after</div>`,
	`<dd><button><div><dt></div></button></dd><p>after</p>`,
	`<li><fieldset><div><fieldset><div><fieldset><div><li></li></div></fieldset></div></fieldset></div></fieldset></li><div style="margin-top:-9999px">after</div>`,
	`<p><button><div>a</div></button><table><p></table>b`,
	`<h1><button><div><h2></div></button></h1>after`,
	`<a href="https://e/"><table><a href="https://f/">x</a></table></a>`,
	`<b><p></b>x</p><i><div></i>y`,
	`<form><table><form></table></form><plaintext></div></div>z`,
	`</div></div></body></html><p>t</p>`,
	`<div class="omx-box omx" id="omx">t</div>`,
	"<p title='\x00\x1b'>a\x00b\x1b$B</p><pre>\n\nx</pre>",
	`<img srcset="javascript:x() 1x, https://e/1 2x,,data:image/svg+xml,x 3x">`,
	`<body background="x" bgcolor="red;} </style>" text=fff style="color:red" dir=rtl class="a b">t`,
	`<frameset><frame src=x></frameset>`,
	`<style>@font-face{font-family:F;src:url(https://e/f)}p{font:12px/1.4 F,serif}</style>`,
}

func TestAttacks(t *testing.T) {
	for _, html := range attacks {
		for _, allow := range []bool{false, true} {
			var opts []Option
			if allow {
				opts = append(opts, AllowRemoteContent())
			}
			r := Sanitize(html, opts...)
			checkOutput(t, r.HTML, allow)
			checkOutput(t, Sanitize(r.HTML, opts...).HTML, allow)
		}
	}
}

// An end tag whose start tag did not survive unwrapping must not close the box.
func TestContentStaysInBox(t *testing.T) {
	r := Sanitize(`<li><button><div><li></li></div></button></li><p>after</p>`)
	checkOutput(t, r.HTML, false)
	if !strings.HasSuffix(r.HTML, "<p>after</p></div></div>") {
		t.Errorf("output %q", r.HTML)
	}
}

// Remote content is told by its scheme in any case: blocked, none of these
// loads; allowed, the output passes the same check.
func TestRemoteSchemesInAnyCase(t *testing.T) {
	for _, in := range []string{
		schemeCase,
		`<img src="HTTP://eD1/a">`,
		`<table background="hTtPs://eD1"><tr><td>x</td></tr></table>`,
		`<p style="background:URL(HttpS://eD1)">x</p>`,
		`<style>p{background-image:url("HTTPS://eD1")}</style><p>x</p>`,
	} {
		for _, allow := range []bool{false, true} {
			var opts []Option
			if allow {
				opts = append(opts, AllowRemoteContent())
			}
			out := Sanitize(in, opts...).HTML
			checkOutput(t, out, allow)
			if got := strings.Contains(out, "eD1"); got != allow {
				t.Errorf("%q with remote content %v: %q", in, allow, out)
			}
		}
	}
}

const schemeCase = `<img srcset="javascript:x() 1|, httPs://eD1 2x,,data:image/svg+xml,x 3x">`

func FuzzSanitize(f *testing.F) {
	for _, html := range attacks {
		f.Add(html, false)
		f.Add(html, true)
	}
	f.Add(schemeCase, true)
	f.Add(schemeCase, false)
	// Font faces however they are spelled, cut off or wrapped: none is kept.
	const face = `{font-family:Arial;src:url(https://example.org/f),local(Courier)}`
	for _, name := range []string{"@font-face", `@\66ont-face`, `@font\-face`, "@FONT-FACE", "@/**/font-face", "@font-face x",
		"@media screen{@font-face", "p{color:red}}@font-face", `a[title=""]{}@font-face`, "<!--@font-face", "p{a:url(}@font-face"} {
		for _, end := range []string{face, face[:len(face)-1], face + "}p{color:blue}", `{font-family:"a}p{x:y}";src:url(x)}`} {
			f.Add("<style>"+name+end+`</style><p style="font:12px Arial">t</p>`, false)
		}
	}
	f.Fuzz(func(t *testing.T, html string, allow bool) {
		opts := []Option{WithLimits(Limits{MaxInput: 20_000, MaxOutput: 1 << 20}),
			WithResolver(func(r Reference) (string, bool) { return "data:image/png;base64,AAAA", r.ContentID })}
		if allow {
			opts = append(opts, AllowRemoteContent())
		}
		r := Sanitize(html, opts...)
		checkOutput(t, r.HTML, allow)
		if again := Sanitize(html, opts...); again.HTML != r.HTML {
			t.Fatalf("not deterministic")
		}
	})
}

func within(n onehtml.Node, name string) bool {
	for p := n.Parent(); p.Valid(); p = p.Parent() {
		if p.Is(name) {
			return true
		}
	}
	return false
}

func walledIn(n onehtml.Node) bool {
	for p := n.Parent(); p.Valid(); p = p.Parent() {
		if wallElements[p.Name()] {
			return true
		}
	}
	return false
}
