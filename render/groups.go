package render

import "recursiveai.org/go/onerender"

// plainGroups turns the header and footer row groups of every table into
// ordinary row groups. The engine draws the header and footer groups again on
// each page a table runs over, and tall ones leave so little room for the rows
// that the header block is pushed off the first page or the attachment list past
// the last one. The styles are changed after the cascade, so that nothing a
// message writes, an important declaration included, can ask for them again.
// Each group still comes first or last in its table, where CSS puts it (CSS 2.2
// section 17.2).
func plainGroups(t *onerender.Tree) {
	var first, last []onerender.NodeID
	stack := []onerender.NodeID{t.Root()}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		var head, foot bool
		for c := range t.Children(id) {
			stack = append(stack, c)
			s := t.Style(c)
			if s == nil || s.Display != onerender.DisplayTableHeaderGroup && s.Display != onerender.DisplayTableFooterGroup {
				continue
			}
			// A table has one header and one footer; further ones already
			// stand where they are written.
			if s.Display == onerender.DisplayTableHeaderGroup && !head {
				first, head = append(first, c), true
			} else if s.Display == onerender.DisplayTableFooterGroup && !foot {
				last, foot = append(last, c), true
			}
			plain := *s
			plain.Display = onerender.DisplayTableRowGroup
			t.SetStyle(c, &plain)
		}
	}
	for _, id := range first {
		parent := t.Parent(id)
		for c := range t.Children(parent) {
			if s := t.Style(c); s != nil && (s.Display == onerender.DisplayTableRowGroup || s.Display == onerender.DisplayTableRow) {
				if c != id {
					t.Remove(id)
					t.InsertBefore(parent, id, c)
				}
				break
			}
		}
	}
	for _, id := range last {
		if parent := t.Parent(id); t.NextSibling(id) != 0 {
			t.Remove(id)
			t.AppendChild(parent, id)
		}
	}
}
