package render

import (
	"fmt"

	"recursiveai.org/go/onehtml"
	"recursiveai.org/go/onerender"
	"recursiveai.org/go/onerender/pdf"
)

// layout is the document laid out as pages.
type layout struct {
	page  *onerender.Page
	dom   *onehtml.Document
	paged *onerender.PagedDocument
}

// layOut parses the document, lays it out as print media and cuts it into at
// most most pages.
func (j *job) layOut(scale float64, most int) (*layout, error) {
	dom, err := onehtml.ParseBytes([]byte(j.doc), onehtml.WithEncoding("utf-8"))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	fonts := j.o.fonts
	if fonts == nil {
		fonts = onerender.NewRegisteredFonts()
	}
	cw, ch := j.o.page.Content()
	p := onerender.NewPage(onerender.Options{
		Width: cw, Height: ch, DevicePixelRatio: scale, Print: true,
		Fonts: fonts, Resources: j.resource, ImageSource: j.imageSource,
	})
	if err := p.LoadDocument(dom); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	plainGroups(p.Tree())
	if err := p.LayoutContext(j.ctx); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	pd, err := p.PaginateContext(j.ctx, onerender.PagedOptions{
		Width: j.o.page.Width, Height: j.o.page.Height, Margin: j.o.page.Margin, MaxPages: most,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	return &layout{page: p, dom: dom, paged: pd}, nil
}

// linkTargets gives the writer the places that links within the message go to.
func (l *layout) linkTargets(w *pdf.Writer) error {
	wanted := map[string]bool{}
	for _, name := range w.LinkTargets() {
		wanted[name] = true
	}
	if len(wanted) == 0 {
		return nil
	}
	found := map[string]onehtml.Node{}
	for n := range l.dom.Nodes() {
		// The sanitiser keeps ids, prefixed, and no anchor names.
		if id := n.ID(); id != "" && wanted[id] {
			if _, seen := found[id]; !seen {
				found[id] = n
			}
		}
	}
	for _, name := range w.LinkTargets() {
		if n, ok := found[name]; ok {
			if at := l.paged.Fragments(l.page.NodeOf(n)); len(at) > 0 {
				if err := w.AddDestination(name, at[0].Page, at[0].Box.Y); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
