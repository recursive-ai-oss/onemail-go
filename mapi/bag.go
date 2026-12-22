package mapi

import (
	"iter"
	"slices"
)

// Bag holds the properties of one object in the order they are stored,
// duplicates included. Where several have the same key, the last one counts.
// The zero Bag is empty and ready to use.
type Bag struct {
	props []Property

	// The index is built when a large bag is first searched.
	byID    map[ID][]int
	byName  map[PropertyName][]int
	indexed bool
	// last is the position of the last property of each key and type.
	last map[typedKey]int
}

// NewBag returns a bag of the given properties. The slice is retained.
func NewBag(props ...Property) Bag { return Bag{props: props} }

// Len returns the number of properties.
func (b *Bag) Len() int { return len(b.props) }

// At returns property i, from 0 in stored order.
func (b *Bag) At(i int) Property { return b.props[i] }

// All returns the properties in stored order.
func (b *Bag) All() iter.Seq[Property] {
	return func(yield func(Property) bool) {
		for _, p := range b.props {
			if !yield(p) {
				return
			}
		}
	}
}

// Add appends properties, keeping any that have the same key.
func (b *Bag) Add(props ...Property) {
	b.props = append(b.props, props...)
	b.drop()
}

// Set replaces every property that has p's key, or for a property that is not
// named p's ID, whatever its type: p takes the place of the first of them, or
// is appended.
func (b *Bag) Set(p Property) {
	k := p.Key()
	at := slices.IndexFunc(b.props, func(q Property) bool { return q.Is(k) })
	if at < 0 {
		b.Add(p)
		return
	}
	b.Delete(k)
	b.props = slices.Insert(b.props, at, p)
	b.drop()
}

// Delete removes every property the key names and reports whether there was
// one.
func (b *Bag) Delete(k Key) bool {
	n := len(b.props)
	b.props = slices.DeleteFunc(b.props, func(q Property) bool { return q.Is(k) })
	b.drop()
	return len(b.props) != n
}

func (b *Bag) drop() { b.byID, b.byName, b.last, b.indexed = nil, nil, nil, false }

type typedKey struct {
	key Key
	t   PropType
}

// small is the size up to which a bag is searched directly.
const small = 32

// positions returns the positions of the properties the key names, in order.
func (b *Bag) positions(k Key, buf []int) []int {
	if len(b.props) <= small {
		for i, p := range b.props {
			if p.Is(k) {
				buf = append(buf, i)
			}
		}
		return buf
	}
	if !b.indexed {
		b.byID, b.byName, b.indexed = map[ID][]int{}, map[PropertyName][]int{}, true
		b.last = map[typedKey]int{}
		for i, p := range b.props {
			if p.Name == nil || p.ID() != 0 {
				b.byID[p.ID()] = append(b.byID[p.ID()], i)
				b.last[typedKey{p.ID(), p.Type()}] = i
			}
			if p.Name != nil {
				b.byName[*p.Name] = append(b.byName[*p.Name], i)
				b.last[typedKey{*p.Name, p.Type()}] = i
			}
		}
	}
	switch k := k.(type) {
	case ID:
		return b.byID[k]
	case PropertyName:
		return b.byName[k]
	}
	return nil
}

// Get returns the property the key names: the last one stored. Where a string
// is held both as Unicode and in the code page, the Unicode one is returned.
func (b *Bag) Get(k Key) (Property, bool) {
	var buf [4]int
	at := b.positions(k, buf[:0])
	if len(at) == 0 {
		return Property{}, false
	}
	p := b.props[at[len(at)-1]]
	if p.Type().Element() == TypeString8 {
		if q, ok := b.Find(k, p.Type()&TypeMulti|TypeUnicode); ok {
			return q, true
		}
	}
	return p, true
}

// Find returns the property the key names that has one of the types, trying the
// types in order and taking the last stored of the first that matches. With no
// type it is [Bag.Get].
func (b *Bag) Find(k Key, types ...PropType) (Property, bool) {
	if len(types) == 0 {
		return b.Get(k)
	}
	var buf [4]int
	at := b.positions(k, buf[:0])
	for _, t := range types {
		// A bag with many properties of one key would otherwise be searched
		// through for each of them.
		if b.indexed {
			if i, ok := b.last[typedKey{k, t}]; ok {
				return b.props[i], true
			}
			continue
		}
		for _, i := range slices.Backward(at) {
			if b.props[i].Type() == t {
				return b.props[i], true
			}
		}
	}
	return Property{}, false
}
