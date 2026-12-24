package render

import (
	"context"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"strings"

	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/internal/visible"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onerender"
	"recursiveai.org/go/onerender/pdf"
	"recursiveai.org/go/onerender/raster"

	// The default fonts.
	_ "recursiveai.org/go/onerender/defaultfonts"
)

// Page is one PNG page.
type Page struct {
	// Number counts from 1 over all the pages of the message.
	Number int
	// PNG is the image file. It is not used again by the package.
	PNG []byte
}

// PDF writes the message to w as a PDF with as many pages as it needs. The
// file is written in one piece at the end, so nothing is written when the
// render fails; a failure of w itself may leave a part of the file.
//
// The errors are those of reading the item and of w, [ErrOptions],
// [ErrPageLimit], [ErrSizeLimit], [ErrTimeLimit] and [ErrEngine].
func PDF(w io.Writer, it item.Item, opts ...Option) (Result, error) {
	return PDFContext(context.Background(), w, it, opts...)
}

// PDFContext is [PDF] that stops when ctx is done and returns its error.
func PDFContext(ctx context.Context, w io.Writer, it item.Item, opts ...Option) (res Result, err error) {
	j, err := start(ctx, it, opts)
	if err != nil {
		return Result{}, err
	}
	defer j.finish(&res, &err)
	if err := j.build(it); err != nil {
		return Result{}, err
	}
	if err := j.fits(); err != nil {
		return Result{}, err
	}

	o := &j.o
	meta := pdf.Metadata{Title: j.title, Language: o.language}
	if meta.Title == "" && o.profile != 0 {
		meta.Title = "(no subject)"
	}
	most := o.limits.MaxPDFPages
	l, err := j.layOut(1, most)
	if err != nil {
		return Result{}, err
	}
	if l.paged.Truncated {
		return Result{}, fmt.Errorf("%w: %w", ErrPageLimit, &item.LimitError{Limit: "PDF pages", Max: int64(most)})
	}
	l.page.ReleaseLayout()
	file, err := pdf.NewWriterContext(j.ctx, pdf.Options{
		Page: o.page, Metadata: meta, Profile: o.profile, Untagged: o.untagged, MaxPages: most, Pixels: l.page,
	})
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	if err := file.AddPaged(l.paged); err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	if err := l.linkTargets(file); err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	// The file is made in memory, so that an error of w can be told apart from
	// one of the engine.
	var data byteWriter
	pr, err := file.Finish(&data)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	if err := j.ctx.Err(); err != nil {
		return Result{}, err
	}
	j.res.Pages, j.res.Written = pr.Pages, pr.Pages
	j.res.Diagnostics = append(l.page.Diagnostics(), pr.Diagnostics...)
	if _, err := w.Write(data.b); err != nil {
		return Result{}, &writeError{err}
	}
	return j.res, nil
}

// PNG renders the message as one image per page and gives them to page in
// order, one at a time, so that only one is held. The pages are those of a
// PDF: lines are not cut. An error from page stops the render and is returned.
//
// The errors are otherwise those of [PDF].
func PNG(it item.Item, page func(Page) error, opts ...Option) (Result, error) {
	return PNGContext(context.Background(), it, page, opts...)
}

// PNGContext is [PNG] that stops when ctx is done and returns its error. The
// time page takes counts towards [Limits.MaxDuration].
func PNGContext(ctx context.Context, it item.Item, page func(Page) error, opts ...Option) (res Result, err error) {
	j, err := start(ctx, it, opts)
	if err != nil {
		return Result{}, err
	}
	defer j.finish(&res, &err)
	o := &j.o
	pw, ph := math.Ceil(o.page.Width*o.scale), math.Ceil(o.page.Height*o.scale)
	if pw*ph > maxPagePixels {
		return Result{}, fmt.Errorf("%w: a page of %.0f by %.0f pixels", ErrOptions, pw, ph)
	}
	if err := j.build(it); err != nil {
		return Result{}, err
	}
	if err := j.fits(); err != nil {
		return Result{}, err
	}

	l, err := j.layOut(o.scale, pdf.DefaultMaxPages)
	if err != nil {
		return Result{}, err
	}
	p, pd := l.page, l.paged
	if pd.Truncated {
		return Result{}, fmt.Errorf("%w: %w", ErrPageLimit,
			&item.LimitError{Limit: "PNG layout pages", Max: pdf.DefaultMaxPages})
	}

	total := len(pd.Pages)
	j.res.Pages = total
	first, last := max(o.first, 1), o.last
	if last == 0 {
		last = total
	}
	if first > total || last > total {
		j.res.defect(DefectPageRangeClamped)
		last = total
	}
	if n := last - first + 1; n > o.limits.MaxPNGPages {
		j.res.defect(DefectPagesLimited)
		last = first + o.limits.MaxPNGPages - 1
	}
	list := onerender.NewDisplayList()
	ro := raster.Options{DevicePixelRatio: o.scale, Background: color.White, Images: p}
	for n := first; n <= last; n++ {
		if err := j.ctx.Err(); err != nil {
			return Result{}, err
		}
		if err := pd.PaintPage(list, n-1, onerender.PaintOptions{}); err != nil {
			return Result{}, fmt.Errorf("%w: %w", ErrEngine, err)
		}
		size := pd.Pages[n-1].PrintSize()
		w, h := int(math.Ceil(size[0]*o.scale)), int(math.Ceil(size[1]*o.scale))
		if float64(w)*float64(h) > maxPagePixels {
			return Result{}, fmt.Errorf("%w: a page of %d by %d pixels", ErrEngine, w, h)
		}
		img, err := raster.RenderContext(j.ctx, list, w, h, ro)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %w", ErrEngine, err)
		}
		data, err := encode(img)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %w", ErrEngine, err)
		}
		if err := page(Page{Number: n, PNG: data}); err != nil {
			return Result{}, &writeError{err}
		}
		j.res.Written++
	}
	j.res.Diagnostics = p.Diagnostics()
	return j.res, nil
}

type byteWriter struct{ b []byte }

func (w *byteWriter) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	return len(p), nil
}

func encode(img image.Image) ([]byte, error) {
	var w byteWriter
	err := png.Encode(&w, img)
	return w.b, err
}

// HTML returns the HTML document that [PDF] and [PNG] lay out: the view of
// display.Render with the subject as its title. It is what the sanitiser
// allowed, so it holds no script; it names remote addresses only if the
// display options allow remote content. The Result has no pages.
func HTML(it item.Item, opts ...Option) (string, Result, error) {
	o, err := newOptions(opts)
	if err != nil {
		return "", Result{}, err
	}
	if it == nil {
		return "", Result{}, fmt.Errorf("%w: no item", ErrOptions)
	}
	j := &job{o: o, ctx: context.Background()}
	if err := j.build(it); err != nil {
		return "", Result{}, err
	}
	return j.doc, j.res, nil
}

// pageStyle is added for a page of its own. The sanitiser clips a message to
// its box so that it cannot cover the page around it; the body stays inside
// that box here too. The clip path says the same a second way, as a safeguard
// for a box that is cut over several pages.
const pageStyle = `html,body{margin:0;padding:0}body{font-family:sans-serif;font-size:14px}` +
	`.omx-box{clip-path:inset(0)}`

// build makes the document and notes what the view left out.
func (j *job) build(it item.Item) error {
	v, err := display.Render(it, j.o.display...)
	if err != nil {
		return err
	}
	if subject, ok := it.Subject(); ok {
		j.title = oneLine(subject)
	}
	var b strings.Builder
	b.Grow(len(v.HTML) + 512)
	b.WriteString(`<!DOCTYPE html><html lang="`)
	b.WriteString(html.EscapeString(j.o.language))
	b.WriteString(`"><head><meta charset="utf-8"><title>`)
	b.WriteString(html.EscapeString(j.title))
	b.WriteString(`</title><style>` + pageStyle + `</style></head><body>`)
	b.WriteString(v.HTML)
	b.WriteString(`</body></html>`)
	j.doc = j.limitImages(b.String())

	j.res.Unresolved = v.Unresolved
	if len(v.Unresolved) > 0 {
		j.res.defect(DefectUnresolvedReference)
	}
	if v.Truncated {
		// Inline images over their limits also mark the view as cut; those
		// are unresolved references, not a shortened body.
		cut, named := false, false
		for _, c := range v.Changes {
			if c.Kind == display.LimitReached {
				named = true
				cut = cut || c.Name != "inline image" && c.Name != "inline images"
			}
		}
		if cut || !named {
			j.res.defect(DefectDisplayTruncated)
		}
	}
	return j.ctx.Err()
}

// fits refuses a document whose layout would cost out of proportion, before
// any of it is done. A new line counts wherever it stands, since whether it
// breaks a line depends on styles.
func (j *job) fits() error {
	most := j.o.limits.MaxElements
	elements := 0
	for rest := j.doc; elements <= most; elements++ {
		i := strings.IndexByte(rest, '<')
		if i < 0 {
			break
		}
		rest = rest[i+1:]
		// An end tag makes nothing of its own.
		if strings.HasPrefix(rest, "/") {
			elements--
		}
	}
	if elements > most || strings.Count(j.doc, "\n") > most-elements {
		return fmt.Errorf("%w: %w", ErrSizeLimit, &item.LimitError{Limit: "elements and lines", Max: int64(most)})
	}
	// Every selector may be tried against every element.
	if selectors := selectorCount(j.doc); selectors > 0 && elements > matchesPerElement*most/selectors {
		return fmt.Errorf("%w: %w", ErrSizeLimit,
			&item.LimitError{Limit: "selectors times elements", Max: int64(matchesPerElement * most)})
	}
	return nil
}

// matchesPerElement times Limits.MaxElements is the most pairs of a selector
// and an element a document may hold.
const matchesPerElement = 100

// selectorCount counts the selectors of the style elements of doc, a comma
// or a rule's opening brace for each.
func selectorCount(doc string) int {
	n := 0
	for {
		_, rest, ok := strings.Cut(doc, "<style")
		if !ok {
			return n
		}
		sheet, after, _ := strings.Cut(rest, "</style")
		n += strings.Count(sheet, "{") + strings.Count(sheet, ",")
		doc = after
	}
}

// oneLine makes a subject fit for a title.
func oneLine(s string) string {
	if len(s) > 1000 {
		n := 1000
		for n > 0 && s[n]&0xC0 == 0x80 {
			n--
		}
		s = s[:n]
	}
	return strings.Join(strings.Fields(visible.Line(s)), " ")
}

// writeError carries an error of the caller's writer or function through
// finish unchanged, whatever the time limit says by then.
type writeError struct{ err error }

func (e *writeError) Error() string { return e.err.Error() }
func (e *writeError) Unwrap() error { return e.err }

type job struct {
	o      options
	parent context.Context
	ctx    context.Context
	cancel context.CancelFunc
	res    Result
	title  string
	doc    string

	images   map[string]bool // address to whether it may be drawn
	pixels   int64
	fetched  map[string]fetched // what the caller's function answered
	unserved map[string]bool
}

func start(ctx context.Context, it item.Item, opts []Option) (*job, error) {
	o, err := newOptions(opts)
	if err != nil {
		return nil, err
	}
	if it == nil {
		return nil, fmt.Errorf("%w: no item", ErrOptions)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	j := &job{o: o, parent: ctx}
	j.ctx, j.cancel = context.WithTimeout(ctx, o.limits.MaxDuration)
	return j, nil
}

// finish releases the timer, turns a panic of the engine into an error and
// says why a stopped render stopped.
func (j *job) finish(res *Result, err *error) {
	defer j.cancel()
	if p := recover(); p != nil {
		*res, *err = Result{}, fmt.Errorf("%w: %v", ErrEngine, p)
	}
	if *err == nil {
		return
	}
	var w *writeError
	switch {
	case errors.As(*err, &w):
		*err = w.err
	case j.parent.Err() != nil:
		*res, *err = Result{}, j.parent.Err()
	case errors.Is(j.ctx.Err(), context.DeadlineExceeded):
		*res, *err = Result{}, fmt.Errorf("%w: %w", ErrTimeLimit,
			&item.LimitError{Limit: "render milliseconds", Max: j.o.limits.MaxDuration.Milliseconds()})
	}
}
