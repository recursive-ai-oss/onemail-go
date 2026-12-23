package render_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/render"
)

// Nothing in a body can paint over what stands before or after it: the header
// block, the card and the attachment list. Each of the three ends in a grey
// rule or begins with one, so red, the body's colour here, may only show
// between the last rule above the body and the rule that opens the list, on
// whatever pages those are.
func TestBodyStaysBetweenHeaderAndList(t *testing.T) {
	const big = `<div style="background:#f00;height:300px">X</div>`
	attacks := map[string]string{
		"overflow":    `<div style="height:10px">` + big + big + big + `</div>`,
		"outline":     `<div style="outline:900px solid #f00;height:10px">x</div>`,
		"shadow":      `<div style="box-shadow:0 0 0 900px #f00;height:10px">x</div>`,
		"margin up":   `<div style="margin-top:-900px">` + big + big + big + big + `</div>`,
		"margin down": big + `<div style="margin-bottom:-900px">` + big + `</div>`,
		"body margin": `<style>body{margin:-900px -900px 0}</style>` + big + big + big + big,
		"float":       `<div style="float:left;width:100%;margin-top:-600px">` + big + big + big + `</div>`,
		"huge type":   `<div style="font-size:900px;line-height:0;color:#f00;letter-spacing:-200px">███</div>`,
		"reversed":    `<div style="display:flex;flex-direction:column-reverse;height:20px">` + big + big + `</div>`,
		"positioned":  `<div style="position:fixed;top:0;left:0;transform:translateY(-300px);background:#f00;height:90px">X</div>`,
		"other boxes": `<style>body ~ *, body + div, :root ~ ul, html ul{display:none;background:#f00}</style>` + big,
	}
	card := func(item.Item) string { return `<div style="height:600px;border-bottom:1px solid #ccc">card</div>` }
	setup := render.PageSetup{Width: 400, Height: 500, Margin: [4]float64{40, 40, 40, 40}}
	for name, attack := range attacks {
		for where, lines := range map[string]int{"at the top": 0, "across a page break": 17, "below a card": 0} {
			opts := []render.Option{render.WithPage(setup)}
			rules := 1 // above the body
			if where == "below a card" {
				opts = append(opts, render.WithDisplay(display.WithCard(card)))
				rules = 2
			}
			m, err := eml.Parse([]byte("From: a@example.org\r\nSubject: S\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
				"--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + paragraphs(lines) + attack +
				"\r\n--b\r\nContent-Disposition: attachment; filename=a.txt\r\n\r\nx\r\n--b--\r\n"))
			if err != nil {
				t.Fatal(err)
			}
			var seen, outside int
			var early []int // red pixels met before each rule was
			if _, err := render.PNG(m, func(p render.Page) error {
				img, err := png.Decode(bytes.NewReader(p.PNG))
				if err != nil {
					return err
				}
				for y := range img.Bounds().Dy() {
					if rule(img, y, 40) {
						early = append(early, seen)
					}
					for x := range img.Bounds().Dx() {
						if color.NRGBAModel.Convert(img.At(x, y)) == (color.NRGBA{255, 0, 0, 255}) {
							seen++
							if x < 40 || x >= 360 || y < 40 || y >= 460 {
								outside++
							}
						}
					}
				}
				return nil
			}, opts...); err != nil {
				t.Errorf("%s %s: %v", name, where, err)
				continue
			}
			if len(early) != rules+1 {
				t.Errorf("%s %s: %d rules show, not %d", name, where, len(early), rules+1)
				continue
			}
			if above, below := early[rules-1], seen-early[rules]; above > 0 || below > 0 || outside > 0 {
				t.Errorf("%s %s: red pixels %d above the body, %d in or below the list, %d in the margins", name, where, above, below, outside)
			}
		}
	}
}

// rule says whether row y holds a grey rule from margin to margin.
func rule(img image.Image, y, margin int) bool {
	for x := margin; x < img.Bounds().Dx()-margin; x++ {
		if color.NRGBAModel.Convert(img.At(x, y)) != (color.NRGBA{204, 204, 204, 255}) {
			return false
		}
	}
	return true
}
