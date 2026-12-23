package render_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"maps"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/render"
)

var magenta = color.NRGBA{255, 0, 255, 255}

func swatch(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:], []byte{255, 0, 255, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// bomb is a PNG of a few bytes whose header declares w by h pixels.
func bomb(w, h uint32) []byte {
	b := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, body []byte) {
		b = binary.BigEndian.AppendUint32(b, uint32(len(body)))
		start := len(b)
		b = append(append(b, kind...), body...)
		b = binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[start:]))
	}
	head := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
	chunk("IHDR", append(head, 8, 2, 0, 0, 0))
	chunk("IDAT", []byte{0x78, 0x9c, 3, 0, 0, 0, 0, 1})
	chunk("IEND", nil)
	return b
}

func mail(t testing.TB, html string, images ...[]byte) *eml.Message {
	t.Helper()
	var b strings.Builder
	b.WriteString("From: Ann <ann@example.org>\r\nTo: bob@example.org\r\nSubject: Figures\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/related; boundary=b\r\n\r\n--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n")
	b.WriteString(html)
	for i, data := range images {
		b.WriteString("\r\n--b\r\nContent-Type: image/png\r\nContent-ID: <i" + string(rune('0'+i)) + "@x>\r\n" +
			"Content-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(data))
	}
	b.WriteString("\r\n--b--\r\n")
	m, err := eml.Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func paragraphs(n int) string {
	return strings.Repeat("<p>A line of the report.</p>", n)
}

// pages renders PNG pages and counts the pure magenta pixels on them.
func pages(t testing.TB, it item.Item, opts ...render.Option) (render.Result, int) {
	t.Helper()
	count := 0
	res, err := render.PNG(it, func(p render.Page) error {
		img, err := png.Decode(bytes.NewReader(p.PNG))
		if err != nil {
			return err
		}
		for y := range img.Bounds().Dy() {
			for x := range img.Bounds().Dx() {
				if color.NRGBAModel.Convert(img.At(x, y)) == magenta {
					count++
				}
			}
		}
		return nil
	}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return res, count
}

func codes(r render.Result) []item.Code {
	var c []item.Code
	for _, d := range r.Defects {
		c = append(c, d.Code)
	}
	return c
}

// hostile names the server in every way a message can name a resource.
const hostile = `<html><head><base href="http://HOST/base/">
<link rel="stylesheet" href="http://HOST/link.css"><link rel="preload" as="image" href="http://HOST/preload">
<meta http-equiv="refresh" content="0;url=http://HOST/refresh">
<style>@import "http://HOST/import.css"; @import url(//HOST/import2.css);
@font-face{font-family:f;src:url(http://HOST/face.woff)}
body{font-family:f;background:url(http://HOST/body-bg)}
.a{background-image:url("//HOST/relative-scheme")}
.b{background-image:u\72l(http://HOST/escaped)}
.c{list-style-image:url(HTTP://HOST/list)}
.d::before{content:url(http://HOST/content)}
.e{border-image:url(http://HOST/border) 30;cursor:url(http://HOST/cursor),auto}
.f{background-image:image-set("http://HOST/set" 1x)}</style></head>
<body background="http://HOST/attr-bg">
<p class="a">a</p><p class="b">b</p><ul class="c"><li>c</li></ul><p class="d">d</p><p class="e">e</p><p class="f">f</p>
<img src="http://HOST/img"><img src="//HOST/img2"><img src="hTtP://HOST/case"><img src="  http://HOST/space  ">
<img src="http&#58;//HOST/entity"><img src="relative.png"><img src="/rooted.png"><img src="\\HOST\share\x.png">
<img src="file:///etc/hostname"><img src="ftp://HOST/ftp"><img src="ws://HOST/ws">
<img srcset="http://HOST/srcset 1x, http://HOST/srcset2 2x"><picture><source srcset="http://HOST/picture"><img></picture>
<input type="image" src="http://HOST/input"><video poster="http://HOST/poster" src="http://HOST/video"></video>
<audio src="http://HOST/audio"></audio><table background="http://HOST/table"><tr><td background="http://HOST/td">x</td></tr></table>
<iframe src="http://HOST/frame" srcdoc="&lt;img src=http://HOST/srcdoc&gt;"></iframe>
<object data="http://HOST/object"></object><embed src="http://HOST/embed">
<svg><image href="http://HOST/svg-image"/><use href="http://HOST/use.svg#a"/></svg>
<img src="data:image/svg+xml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciPjxpbWFnZSBocmVmPSJodHRwOi8vSE9TVC9pIi8+PC9zdmc+">
<div style="background:url(http://HOST/inline)">x</div><img src="cid:missing"><a href="http://HOST/link">a link</a>
</body></html>`

// TestNoNetwork renders a message that names a listening server in many ways,
// with remote content blocked and allowed, and requires that nothing connects.
func TestNoNetwork(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback:", err)
	}
	defer l.Close()
	var connections atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			c.Close()
		}
	}()
	m := mail(t, strings.ReplaceAll(hostile, "HOST", l.Addr().String()))

	var asked []string
	supplied := render.WithResources(func(u string) ([]byte, bool) {
		asked = append(asked, u)
		return nil, false
	})
	for name, opts := range map[string][]render.Option{
		"blocked": {supplied},
		"allowed": {render.WithDisplay(display.AllowRemoteContent(),
			display.AllowSchemes("file", "ftp", "ws"))},
		"allowed and supplied": {render.WithDisplay(display.AllowRemoteContent()), supplied},
	} {
		asked = nil
		if _, err := render.PDF(io.Discard, m, opts...); err != nil {
			t.Fatal(name, err)
		}
		res, _ := pages(t, m, opts...)
		switch name {
		case "blocked":
			if len(asked) != 0 || len(res.Unserved) != 0 {
				t.Errorf("blocked: asked %q, unserved %q", asked, res.Unserved)
			}
		case "allowed":
			if len(res.Unserved) == 0 || !slices.Contains(codes(res), render.DefectResourceNotServed) {
				t.Errorf("allowed: the layout asked for nothing, so the test reaches no loader: %v", codes(res))
			}
		default:
			for _, u := range asked {
				if l := strings.ToLower(u); !strings.HasPrefix(l, "http://") && !strings.HasPrefix(l, "https://") {
					t.Errorf("the caller was asked for %q", u)
				}
			}
		}
	}
	// A connection made just before the end is still queued.
	time.Sleep(100 * time.Millisecond)
	if n := connections.Load(); n != 0 {
		t.Errorf("%d connections to the server the message names", n)
	}
}

func TestResourcesAreAskedOnceAndDrawn(t *testing.T) {
	m := mail(t, `<img src="http://example.org/a.png"><img src="http://example.org/a.png">`)
	calls := 0
	res, n := pages(t, m, render.WithDisplay(display.AllowRemoteContent()),
		render.WithResources(func(string) ([]byte, bool) { calls++; return swatch(20, 20), true }))
	if calls != 1 || n < 700 || len(res.Defects) != 0 {
		t.Errorf("calls %d, pixels %d, defects %v", calls, n, codes(res))
	}
}

// TestImageLimits gives images that declare far more pixels than their bytes,
// by every way an image reaches the layout.
func TestImageLimits(t *testing.T) {
	small, huge := swatch(20, 20), bomb(30000, 30000)
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(huge)
	for name, html := range map[string]string{
		"attached":   `<img src="cid:i1@x" width="20" height="20">`,
		"written":    `<img src="` + uri + `" width="20" height="20">`,
		"background": `<div style="width:20px;height:20px;background-image:url(` + uri + `)">x</div>`,
		"sheet":      `<style>p{background:url("` + uri + `")}</style><p>x</p>`,
		"remote":     `<img src="http://example.org/big.png" width="20" height="20">`,
	} {
		t.Run(name, func(t *testing.T) {
			res, n := pages(t, mail(t, `<img src="cid:i0@x">`+html, small, huge),
				render.WithDisplay(display.AllowRemoteContent()),
				render.WithResources(func(string) ([]byte, bool) { return huge, true }))
			if !slices.Contains(codes(res), render.DefectImageLimited) || n < 350 {
				t.Errorf("defects %v, pixels of the small image %d", codes(res), n)
			}
		})
	}
	t.Run("total", func(t *testing.T) {
		m := mail(t, `<img src="cid:i0@x"><img src="cid:i1@x">`, swatch(20, 20), swatch(30, 30))
		res, n := pages(t, m, render.WithLimits(render.Limits{MaxTotalImagePixels: 1000}))
		if !slices.Equal(codes(res), []item.Code{render.DefectImageLimited}) || n > 500 {
			t.Errorf("defects %v, pixels %d", codes(res), n)
		}
		if res, n := pages(t, m); len(res.Defects) != 0 || n < 1200 {
			t.Errorf("without the limit: defects %v, pixels %d", codes(res), n)
		}
	})
}

// TestHostileLayout renders inputs made to be expensive. Each must end, within
// the time limit or a little after it, with pages or a limit error.
func TestHostileLayout(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: lays out inputs made to be expensive")
	}
	cases := map[string]string{
		"deep":        strings.Repeat("<div>", 100000) + "x",
		"deep tables": strings.Repeat("<table><tr><td>", 3000) + "x",
		"deep rows":   strings.Repeat(`<div style="display:table-row">`, 200) + "x",
		"row chains":  strings.Repeat(strings.Repeat(`<div style="display:table-row">`, 20)+"x"+strings.Repeat("</div>", 20), 2000),
		"many cells":  "<table>" + strings.Repeat("<tr><td>x</td><td>y</td></tr>", 20000) + "</table>",
		"floats":      strings.Repeat(`<div style="float:left;width:3px">x</div>`, 20000),
		"one word":    strings.Repeat("x", 1<<20),
		"tall":        `<div style="height:2000000000px">x</div>y`,
		"margins":     strings.Repeat(`<p style="margin-top:100000000px">x</p>`, 100),
		"huge font":   `<p style="font-size:100000px">` + strings.Repeat("W ", 2000) + "</p>",
		"tiny page":   paragraphs(50),
		"columns":     `<div style="column-count:1000000">` + paragraphs(2000) + "</div>",
		"grid":        `<div style="display:grid;grid-template-columns:repeat(10000,1px)">` + paragraphs(2000) + "</div>",
		"backgrounds": `<div style="height:100000px;background:url(cid:i0@x)">x</div>`,
	}
	for _, name := range slices.Sorted(maps.Keys(cases)) {
		html := cases[name]
		t.Run(name, func(t *testing.T) {
			opts := []render.Option{render.WithLimits(render.Limits{MaxDuration: 5 * time.Second, MaxPNGPages: 2, MaxPDFPages: 200})}
			if name == "tiny page" {
				opts = append(opts, render.WithPage(render.PageSetup{Width: 4, Height: 4}))
			}
			m := mail(t, html, swatch(1, 1))
			for _, output := range []string{"pdf", "png"} {
				began := time.Now()
				var err error
				if output == "pdf" {
					_, err = render.PDF(io.Discard, m, opts...)
				} else {
					_, err = render.PNG(m, func(render.Page) error { return nil }, opts...)
				}
				took := time.Since(began)
				t.Logf("%s %v %v", output, took.Round(time.Millisecond), err)
				if err != nil && !errors.Is(err, item.ErrLimit) {
					t.Errorf("%s: %v", output, err)
				}
				if took > 40*time.Second {
					t.Errorf("%s took %v", output, took)
				}
			}
		})
	}
}

func TestLimitsAndErrors(t *testing.T) {
	long := mail(t, paragraphs(300))
	var out bytes.Buffer
	_, err := render.PDF(&out, long, render.WithLimits(render.Limits{MaxPDFPages: 2}))
	var limit *item.LimitError
	if !errors.Is(err, render.ErrPageLimit) || !errors.As(err, &limit) || limit.Max != 2 || out.Len() != 0 {
		t.Errorf("page limit: %v, %d bytes", err, out.Len())
	}
	_, err = render.PDF(&out, long, render.WithLimits(render.Limits{MaxDuration: time.Nanosecond}))
	if !errors.Is(err, render.ErrTimeLimit) || !errors.Is(err, item.ErrLimit) || out.Len() != 0 {
		t.Errorf("time limit: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = render.PDFContext(ctx, &out, long); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	stop := errors.New("stop")
	calls := 0
	_, err = render.PNG(long, func(render.Page) error { calls++; return stop })
	if err != stop || calls != 1 {
		t.Errorf("callback error: %v after %d calls", err, calls)
	}
	for name, o := range map[string]render.Option{
		"empty page":    render.WithPage(render.PageSetup{}),
		"no room":       render.WithPage(render.PageSetup{Width: 100, Height: 100, Margin: [4]float64{0, 60, 0, 60}}),
		"scale":         render.WithScale(0),
		"range":         render.WithPageRange(3, 2),
		"pixels":        render.WithPage(render.PageSetup{Width: 14400, Height: 14400}),
		"negative page": render.WithPageRange(-1, 0),
	} {
		if _, err := render.PNG(long, func(render.Page) error { return nil }, o); !errors.Is(err, render.ErrOptions) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := render.PDF(&out, long, render.Untagged(), render.WithProfile(render.PDFA2a)); !errors.Is(err, render.ErrOptions) {
		t.Errorf("untagged profile: %v", err)
	}
}

func TestPageRange(t *testing.T) {
	long := mail(t, paragraphs(150))
	var numbers []int
	res, err := render.PNG(long, func(p render.Page) error {
		numbers = append(numbers, p.Number)
		return nil
	}, render.WithPageRange(2, 99))
	if err != nil {
		t.Fatal(err)
	}
	if res.Pages < 3 || res.Written != res.Pages-1 || numbers[0] != 2 ||
		!slices.Equal(codes(res), []item.Code{render.DefectPageRangeClamped}) {
		t.Errorf("%+v %v", res, numbers)
	}
}

// TestLongMessageKeepsAllPages guards against the sanitiser's clipping box
// cutting a message at the first page break.
func TestLongMessageKeepsAllPages(t *testing.T) {
	m := mail(t, paragraphs(150)+`<img src="cid:i0@x">`, swatch(20, 20))
	res, n := pages(t, m)
	if res.Pages < 3 || n < 350 {
		t.Errorf("%d pages, %d pixels of the image at the end", res.Pages, n)
	}
}

func TestSameBytes(t *testing.T) {
	m := mail(t, paragraphs(3)+`<img src="cid:i0@x">`, swatch(20, 20))
	var a, b bytes.Buffer
	for _, w := range []*bytes.Buffer{&a, &b} {
		if _, err := render.PDF(w, m); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("two renders of one message differ")
	}
}

func FuzzDocumentRender(f *testing.F) {
	f.Add(`<p>Hello <img src="cid:i0@x"></p>`)
	f.Add(`<table><tr><td style="height:1e5px">x</table><img src="data:image/png;base64,iVBORw0KGgo=">`)
	f.Add(`<div style="float:left;margin:-999999px;columns:9">a<br>b</div><a href=#x>x</a>`)
	f.Fuzz(func(t *testing.T, html string) {
		// Tight limits and small pages keep an input to a fraction of a second, so
		// that many are tried. TestLimits covers what the limits are for.
		limits := render.WithLimits(render.Limits{MaxDuration: 500 * time.Millisecond, MaxPDFPages: 3, MaxPNGPages: 1})
		m := mail(t, html, swatch(2, 2))
		if _, err := render.PDF(io.Discard, m, limits); errors.Is(err, render.ErrEngine) {
			t.Error(err)
		}
		if _, err := render.PNG(m, func(render.Page) error { return nil }, limits, render.WithScale(0.25)); errors.Is(err, render.ErrEngine) {
			t.Error(err)
		}
	})
}

// TestNestedRows: table rows nested deeper than real mail has them must end.
func TestNestedRows(t *testing.T) {
	for name, open := range map[string]string{
		"rows":             `<div style="display:table-row">`,
		"cells":            `<div style="display:table-cell">`,
		"anonymous":        `<div style="display:table"><div>`,
		"inherited":        `<div style="display:table-row"><div style="display:inherit">`,
		"by a style sheet": `<style>i{display:table-row}</style><i>`,
	} {
		if _, err := render.PDF(io.Discard, mail(t, strings.Repeat(open, 60)+"x")); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLinkWithinMessage(t *testing.T) {
	m := mail(t, `<a href="#end">go</a>`+paragraphs(100)+`<p id="end">end</p>`)
	var w bytes.Buffer
	if _, err := render.PDF(&w, m); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(w.Bytes(), []byte("/Dest")) {
		t.Error("no destination for the link")
	}
}

// TestEnormousHeight: a page a billion pixels high ends at a limit.
func TestEnormousHeight(t *testing.T) {
	m := mail(t, `<table><tr><td style="height:1e9px">x</table>`)
	limits := render.WithLimits(render.Limits{MaxPDFPages: 20})
	if _, err := render.PDF(io.Discard, m, limits); !errors.Is(err, item.ErrLimit) {
		t.Error(err)
	}
}
