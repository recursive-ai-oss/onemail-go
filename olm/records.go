package olm

// Building records out of a document: one record at a time, each given away as
// soon as its end tag is read.

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
)

// recordKinds are the elements that are records, and the kind of each.
var recordKinds = map[string]item.Kind{
	"email": item.KindMessage, "appointment": item.KindAppointment, "contact": item.KindContact,
	"task": item.KindTask, "note": item.KindNote, "group": item.KindDistributionList, "category": item.KindOther,
}

var roots = map[string]bool{
	"emails": true, "appointments": true, "contacts": true, "tasks": true, "notes": true, "groups": true,
	"categories": true,
}

type builder struct {
	limits *Limits
	// emit receives each record with its place among the records of the
	// document; it returns false to stop.
	emit func(*Element, int) bool
	// fail records a defect of the entry.
	fail func(item.Code)

	depth    int
	badRoot  bool
	declared int // elementCount, -1 when absent
	records  int
	stopped  bool

	open     []openElement // the record being built, outermost first
	spare    *textBuffers
	drop     item.Code // why the current record is dropped, "" if it is not
	inRecord bool
	elements int
	bytes    int64
}

// textBuffers holds the room that the text of open elements is gathered in, so
// that each text is allocated once, at its own size.
type textBuffers [][]byte

// maxSpare is the largest buffer that is used again.
const maxSpare = 64 << 10

func (t *textBuffers) get() []byte {
	n := len(*t)
	if n == 0 {
		return nil
	}
	b := (*t)[n-1]
	*t = (*t)[:n-1]
	return b
}

func (t *textBuffers) put(b []byte) {
	if cap(b) > 0 && cap(b) <= maxSpare && len(*t) < 16 {
		*t = append(*t, b[:0])
	}
}

var spares = sync.Pool{New: func() any { return new(textBuffers) }}

type openElement struct {
	e     *Element
	text  []byte
	chars int
}

func (b *builder) start(name string, attrs []Attr, truncated bool) {
	b.depth++
	switch b.depth {
	case 1:
		b.declared = -1
		if !roots[name] {
			b.badRoot = true
			b.fail(DefectUnrecognisedRoot)
		}
		for _, a := range attrs {
			if a.Name == "elementCount" {
				if n, ok := number(a.Value); ok {
					b.declared = n
				} else {
					b.fail(DefectBadNumber)
				}
			}
		}
		return
	case 2:
		if _, ok := recordKinds[name]; !ok || b.badRoot {
			return
		}
		b.inRecord, b.drop, b.elements, b.bytes = true, "", 0, 0
	}
	if !b.inRecord || b.drop != "" {
		return
	}
	b.elements++
	b.bytes += int64(len(name)) + attrCost
	for _, a := range attrs {
		b.bytes += int64(len(a.Name)+len(a.Value)) + attrCost
	}
	switch {
	case b.depth > b.limits.MaxXMLDepth:
		b.discard(DefectXMLTooDeep)
	case b.elements > b.limits.MaxElements:
		b.discard(DefectXMLTooManyElements)
	case truncated || b.bytes > b.limits.MaxRecordBytes:
		b.discard(DefectXMLTooLarge)
	default:
		e := &Element{Name: name, Attrs: attrs}
		if n := len(b.open); n > 0 {
			parent := b.open[n-1].e
			parent.Children = append(parent.Children, e)
		}
		b.open = append(b.open, openElement{e: e, text: b.spare.get()})
	}
}

func (b *builder) discard(why item.Code) {
	b.drop, b.open = why, b.open[:0]
	b.fail(why)
}

func (b *builder) text(t []byte) {
	if !b.inRecord || b.drop != "" || len(b.open) == 0 {
		return
	}
	o := &b.open[len(b.open)-1]
	for _, c := range t {
		if utf8.RuneStart(c) {
			o.chars++
		}
	}
	b.bytes += int64(len(t))
	if o.chars > b.limits.MaxTextLength || b.bytes > b.limits.MaxRecordBytes {
		b.discard(DefectXMLTooLarge)
		return
	}
	o.text = append(o.text, t...)
}

func (b *builder) end() bool {
	depth := b.depth
	b.depth--
	if !b.inRecord {
		return true
	}
	if b.drop == "" {
		o := b.open[len(b.open)-1]
		b.open = b.open[:len(b.open)-1]
		if len(o.e.Children) == 0 || len(bytes.Trim(o.text, " \t\n")) > 0 {
			o.e.Text = validUTF8(string(o.text))
		}
		b.spare.put(o.text)
		if depth == 2 {
			b.inRecord = false
			b.records++
			if !b.emit(o.e, b.records-1) {
				b.stopped = true
				return false
			}
		}
		return true
	}
	if depth == 2 {
		b.inRecord = false
		b.records++
	}
	return true
}

// validUTF8 is strings.ToValidUTF8 with a quick way out for text that is valid.
func validUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

// readRecords reads one record file. The error it returns is the reader's own
// or errMalformed.
func readRecords(r io.Reader, limits *Limits, emit func(*Element, int) bool, fail func(item.Code)) (stopped bool, err error) {
	b := &builder{limits: limits, emit: emit, fail: fail}
	b.spare = spares.Get().(*textBuffers)
	defer spares.Put(b.spare)
	x := &xmlReader{h: b, maxDepth: limits.MaxXMLDepth, maxText: limits.MaxTextLength, maxBytes: limits.MaxRecordBytes}
	err = x.parse(r)
	if x.unknown {
		fail(DefectXMLMalformed)
	}
	if err == nil && !b.stopped && !b.badRoot && b.declared >= 0 && b.declared != b.records {
		fail(DefectElementCountMismatch)
	}
	return b.stopped, err
}

// number reads a whole number as Outlook writes it, such as "1E0".
func number(s string) (int, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f != f || f < -1<<31 || f > 1<<31 || f != float64(int(f)) {
		return 0, false
	}
	return int(f), true
}
