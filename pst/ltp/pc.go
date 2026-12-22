package ltp

import (
	"iter"

	"recursiveai.org/go/onemail/mapi"
)

// PropertyContext is a list of properties by identifier (MS-PST section 2.3.3).
type PropertyContext struct {
	t *BTH
}

// Property is a property of a [PropertyContext].
type Property struct {
	// ID is the property identifier and Type the property type as MS-OXCDATA
	// section 2.11.1 numbers them.
	ID   uint16
	Type mapi.PropType
	// Value refers to the value's bytes.
	Value Value
}

const (
	pcKeySize   = 2
	pcValueSize = 6
)

// PropertyContext opens the heap as a property context. It returns nil, with a
// defect, when the heap holds something else.
func (h *Heap) PropertyContext() (*PropertyContext, error) {
	if !h.ok {
		return nil, nil
	}
	if h.client != ClientPropertyContext {
		h.report(DefectHeapClientSignature, h.offset(0), 0)
		return nil, nil
	}
	t, err := h.BTH(h.root)
	if t == nil || err != nil {
		return nil, err
	}
	if t.KeySize != pcKeySize || t.ValueSize != pcValueSize {
		h.report(DefectPCBadShape, h.offset(h.root.Block()), 0)
		return nil, nil
	}
	return &PropertyContext{t}, nil
}

// inlineSize returns the length of a property value kept in the record itself,
// or -1 for a type kept elsewhere: the fixed-size types of four bytes or less.
func inlineSize(typ mapi.PropType) int {
	switch typ {
	case mapi.TypeUnspecified, mapi.TypeNull:
		return 0
	case mapi.TypeInt16:
		return 2
	case mapi.TypeInt32, mapi.TypeFloat32, mapi.TypeError:
		return 4
	case mapi.TypeBoolean:
		return 1
	}
	return -1
}

func (p *PropertyContext) property(id, rec []byte) Property {
	h := p.t.h
	out := Property{ID: le.Uint16(id), Type: mapi.PropType(le.Uint16(rec))}
	if n := inlineSize(out.Type); n >= 0 {
		out.Value = inline(h, rec[2:2+n])
	} else {
		out.Value = reference(h, HNID(le.Uint32(rec[2:])))
		out.Value.from = uint64(out.ID) + 1
	}
	return out
}

// Properties lists the properties in identifier order. An error is an I/O
// failure and ends the sequence.
func (p *PropertyContext) Properties() iter.Seq2[Property, error] {
	return func(yield func(Property, error) bool) {
		for r, err := range p.t.Records() {
			if err != nil {
				yield(Property{}, err)
				return
			}
			if !yield(p.property(r.Key, r.Value), nil) {
				return
			}
		}
	}
}

// Property looks a property up by identifier.
func (p *PropertyContext) Property(id uint16) (Property, bool, error) {
	key := le.AppendUint16(nil, id)
	rec, ok, err := p.t.Find(key)
	if !ok || err != nil {
		return Property{}, false, err
	}
	return p.property(key, rec), true, nil
}
