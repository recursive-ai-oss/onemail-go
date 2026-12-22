package render

import (
	"fmt"

	"recursiveai.org/go/onehtml"
	"recursiveai.org/go/onemail/item"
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
	if err := p.LayoutContext(j.ctx); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	if err := checkRows(p.Tree()); err != nil {
		return nil, err
	}
	pd, err := p.PaginateContext(j.ctx, onerender.PagedOptions{
		Width: j.o.page.Width, Height: j.o.page.Height, Margin: j.o.page.Margin, MaxPages: most,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEngine, err)
	}
	return &layout{page: p, dom: dom, paged: pd}, nil
}

// maxRowWork bounds the cost of finding page breaks in nested table rows.
const maxRowWork = 1 << 22

// checkRows refuses table rows nested so that pagination would not end. The
// engine looks into a row's cells twice at each level of nesting, so its work
// doubles with each, and it cannot be cancelled while it does: a few hundred
// bytes of hostile mail would hold a processor for years. The rows counted are
// those the styles make, anonymous ones included (CSS 2.2 section 17.2.1).
func checkRows(t *onerender.Tree) error {
	type step struct {
		id     onerender.NodeID
		parent onerender.Display
		rows   int // the rows around the node
	}
	var work int64
	stack := []step{{id: t.Root()}}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		var display onerender.Display
		rows := s.rows
		if st := t.Style(s.id); st != nil {
			display = st.Display
			if display == onerender.DisplayNone {
				continue
			}
			if makesRow(display, s.parent) {
				if rows < 62 {
					rows++
				}
				work += 1 << min(rows-1, 40)
				if work > maxRowWork {
					return fmt.Errorf("%w: %w", ErrEngine,
						&item.LimitError{Limit: "nested table rows", Max: maxRowWork})
				}
			}
		}
		for c := t.FirstChild(s.id); c != onerender.NoNode; c = t.NextSibling(c) {
			stack = append(stack, step{c, display, rows})
		}
	}
	return nil
}

func makesRow(display, parent onerender.Display) bool {
	switch display {
	case onerender.DisplayTableRow:
		return true
	case onerender.DisplayTableCell:
		return parent != onerender.DisplayTableRow
	case onerender.DisplayTableRowGroup, onerender.DisplayTableHeaderGroup, onerender.DisplayTableFooterGroup:
		return false
	}
	switch parent {
	case onerender.DisplayTable, onerender.DisplayInlineTable, onerender.DisplayTableRowGroup,
		onerender.DisplayTableHeaderGroup, onerender.DisplayTableFooterGroup:
		return true
	}
	return false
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
