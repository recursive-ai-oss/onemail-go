package contact

import (
	"io"
	"slices"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
)

// File is a vCard stream: any number of cards. It is not safe for concurrent
// use while it is being changed.
type File struct {
	doc *cl.Document
}

// Parse reads vCard data. It retains data, which must not be modified while
// the file is in use. Malformed content is not an error.
func Parse(data []byte, opts ...cl.Option) (*File, error) {
	d, err := cl.Parse(data, opts...)
	if err != nil {
		return nil, err
	}
	return &File{d}, nil
}

// FromDocument views a document as a vCard file.
func FromDocument(d *cl.Document) *File { return &File{d} }

// New returns a file with no cards.
func New() *File { return &File{cl.New()} }

// Add appends an empty card of the version.
func (f *File) Add(v Version) (*Card, error) {
	c, err := cl.NewComponent("VCARD")
	if err != nil {
		return nil, err
	}
	if _, err := c.Set("VERSION", string(v)); err != nil {
		return nil, err
	}
	if err := f.doc.Root.Add(c); err != nil {
		return nil, err
	}
	return &Card{c, f}, nil
}

// Document returns the underlying content lines.
func (f *File) Document() *cl.Document { return f.doc }

// WriteTo writes the file. An unchanged one is written byte for byte as read.
func (f *File) WriteTo(w io.Writer) (int64, error) { return f.doc.WriteTo(w) }

// Defects returns what was repaired, guessed or refused while reading.
func (f *File) Defects() []item.Defect { return f.doc.Defects() }

// Cards returns the VCARD components in order, those nested in other cards,
// as vCard 2.1 agents are, included.
func (f *File) Cards() []*Card {
	var out []*Card
	stack := []*cl.Component{f.doc.Root}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if c.Is("VCARD") {
			out = append(out, &Card{c, f})
		}
		for _, n := range slices.Backward(c.Nodes()) {
			if x, ok := n.(*cl.Component); ok {
				stack = append(stack, x)
			}
		}
	}
	return out
}
