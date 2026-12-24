package render_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/render"
)

func drawn(t *testing.T, body string) []image.Image {
	t.Helper()
	m, err := eml.Parse([]byte("From: a@example.org\r\nSubject: S\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + body +
		"\r\n--b\r\nContent-Disposition: attachment; filename=a.txt\r\n\r\nx\r\n--b--\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	var pages []image.Image
	setup := render.PageSetup{Width: 400, Height: 500, Margin: [4]float64{40, 40, 40, 40}}
	if _, err := render.PNG(m, func(p render.Page) error {
		img, err := png.Decode(bytes.NewReader(p.PNG))
		pages = append(pages, img)
		return err
	}, render.WithPage(setup)); err != nil {
		t.Fatal(err)
	}
	return pages
}

// rules gives the page and row of each grey rule: one ends the header block and
// one opens the attachment list.
func rules(pages []image.Image) (at [][2]int) {
	for n, img := range pages {
		for y := range img.Bounds().Dy() {
			if rule(img, y, 40) {
				at = append(at, [2]int{n, y})
			}
		}
	}
	return at
}

// Column headings and totals of ordinary height are drawn on every page a long
// table runs over.
func TestRowGroupsRepeat(t *testing.T) {
	bar := func(c string) string {
		return `<tr><td><div style="height:30px;background:` + c + `">x</div></td></tr>`
	}
	body := strings.Repeat(`<tr><td><div style="height:100px">r</div></td></tr>`, 12)
	pages := drawn(t, "<table><thead>"+bar("#f00")+"</thead><tfoot>"+bar("#00f")+"</tfoot><tbody>"+body+"</tbody></table>")
	if len(pages) < 3 {
		t.Fatalf("%d pages", len(pages))
	}
	// The last page may hold only the end of the attachment list.
	for n, img := range pages[:len(pages)-1] {
		if !shows(img, color.NRGBA{255, 0, 0, 255}) || !shows(img, color.NRGBA{0, 0, 255, 255}) {
			t.Errorf("page %d of %d lacks the header or footer row", n+1, len(pages))
		}
	}
}

func shows(img image.Image, want color.NRGBA) bool {
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if color.NRGBAModel.Convert(img.At(x, y)) == want {
				return true
			}
		}
	}
	return false
}

// Tall header and footer rows are not repeated, however a message asks for
// them: they would push the header block off the first page or the attachment
// list past the last. Rows just short enough to repeat, in tables inside tables,
// leave both where they are too.
func TestRepeatedRowsKeepHeader(t *testing.T) {
	const big = `<div style="height:300px">X</div>`
	const tall = `<div style="height:700px">X</div>`
	row := func(s string) string { return "<tr><td>" + s + "</td></tr>" }
	table := func(attr, head, foot string) string {
		return "<table" + attr + "><thead>" + row(head) + "</thead><tfoot>" + row(foot) + "</tfoot><tbody>" + row(big+big+big) + "</tbody></table>"
	}
	cell := `<div style="display:table-row"><div style="display:table-cell">` + big + `</div></div>`
	groups := func(header, footer string) string {
		return `<div style="display:table"><div style="` + header + `">` + cell + `</div><div style="` + footer + `">` + cell + `</div><div>` + cell + cell + cell + `</div></div>`
	}
	// 104 pixels is just under a quarter of the 420 between the margins.
	repeating := strings.Repeat(row(`<div style="height:150px">r</div>`), 6)
	for range 5 {
		repeating = row(`<table style="border-spacing:0 40px"><thead>` + row(`<div style="height:104px">h</div>`) +
			`</thead><tfoot>` + row(`<div style="height:104px">f</div>`) + "</tfoot><tbody>" + repeating + "</tbody></table>")
	}
	repeating = "<table>" + repeating + "</table>"
	plain := rules(drawn(t, "<p>x</p>"))
	if len(plain) != 2 {
		t.Fatalf("rules of a plain message: %v", plain)
	}
	for name, body := range map[string]string{
		"elements":         table("", big, big),
		"pulled up":        table(` style="margin-top:-900px"`, tall, tall),
		"inline":           groups("display:table-header-group", "display:table-footer-group"),
		"inline important": groups("display:table-header-group !important", "display:table-footer-group !important"),
		"style sheet": `<style>div.h{display:table-header-group !important}div.f{display:table-footer-group !important}</style>` +
			`<div style="display:table"><div class="h">` + cell + `</div><div class="f">` + cell + `</div><div>` + cell + cell + cell + `</div></div>`,
		"reverted":          `<table><thead style="display:revert !important">` + row(big) + `</thead><tfoot style="display:revert !important">` + row(big) + `</tfoot><tbody>` + row(big) + `</tbody></table>`,
		"body rows":         `<table><tbody style="display:table-header-group">` + row(big) + `</tbody><tbody style="display:table-footer-group">` + row(big) + `</tbody><tbody>` + row(big+big+big) + `</tbody></table>`,
		"nested":            "<table>" + row(table("", big, big)) + "</table>",
		"repeating, nested": repeating,
	} {
		pages := drawn(t, body)
		at := rules(pages)
		if len(pages) > 20 || len(at) != 2 || at[0] != plain[0] {
			t.Errorf("%s: %d pages, rules at %v, want the first at %v", name, len(pages), at, plain[0])
		}
	}
}

// A header group still comes before the rows and a footer group after them,
// wherever the table writes them.
func TestRowGroupOrder(t *testing.T) {
	block := func(tag, c string) string {
		return "<" + tag + `><tr><td style="background:` + c + `;height:40px">x</td></tr></` + tag + ">"
	}
	pages := drawn(t, "<table><caption>c</caption>"+block("tfoot", "#00f")+block("tbody", "#0f0")+block("thead", "#f00")+"</table>")
	var order []color.NRGBA
	img := pages[0]
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if (c == color.NRGBA{255, 0, 0, 255} || c == color.NRGBA{0, 255, 0, 255} || c == color.NRGBA{0, 0, 255, 255}) &&
				(len(order) == 0 || order[len(order)-1] != c) {
				order = append(order, c)
			}
		}
	}
	want := []color.NRGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}
	if len(order) != 3 || order[0] != want[0] || order[1] != want[1] || order[2] != want[2] {
		t.Errorf("rows painted in the order %v", order)
	}
}
