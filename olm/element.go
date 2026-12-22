package olm

// Element is one element of a record, as the file holds it.
type Element struct {
	Name  string
	Attrs []Attr
	// Text is the character data directly inside the element, with references
	// resolved. White space between child elements is left out.
	Text     string
	Children []*Element
}

// Attr is one attribute, its name as written, prefix included.
type Attr struct {
	Name, Value string
}

// Attr returns the value of the named attribute. Names are compared exactly.
// It is safe to call on a nil element.
func (e *Element) Attr(name string) (value string, ok bool) {
	if e != nil {
		for _, a := range e.Attrs {
			if a.Name == name {
				return a.Value, true
			}
		}
	}
	return "", false
}

// Child returns the first child element of the given name, or nil. It is safe
// to call on a nil element.
func (e *Element) Child(name string) *Element {
	if e != nil {
		for _, c := range e.Children {
			if c.Name == name {
				return c
			}
		}
	}
	return nil
}

// ChildText returns the text of the first child of the given name, or "".
func (e *Element) ChildText(name string) string {
	if c := e.Child(name); c != nil {
		return c.Text
	}
	return ""
}

// ChildrenNamed returns the children of the given name, in order.
func (e *Element) ChildrenNamed(name string) []*Element {
	var out []*Element
	if e != nil {
		for _, c := range e.Children {
			if c.Name == name {
				out = append(out, c)
			}
		}
	}
	return out
}

// Count returns the number of elements in the tree, e included.
func (e *Element) Count() int {
	if e == nil {
		return 0
	}
	n := 0
	for stack := []*Element{e}; len(stack) > 0; n++ {
		top := stack[len(stack)-1]
		stack = append(stack[:len(stack)-1], top.Children...)
	}
	return n
}
