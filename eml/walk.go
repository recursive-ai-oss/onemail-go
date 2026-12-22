package eml

import "iter"

// Position is where an entity stands in the tree that [Entity.Walk] goes
// through.
type Position struct {
	// Parent holds the entity: a multipart, or a message/rfc822 entity for the
	// root of the message inside it. It is nil for the entity walked from.
	Parent *Entity
	// Depth is the number of entities that hold it, from the one walked from,
	// which is at depth 0.
	Depth int
	// Index is its place among the parts of Parent, from 0.
	Index int
}

// Walk returns e and every entity inside it, in the order of [Entity.All],
// each with its position. The positions are those of the tree as it is walked,
// so they stay right when the tree has been edited.
func (e *Entity) Walk() iter.Seq2[Position, *Entity] {
	return func(yield func(Position, *Entity) bool) {
		type next struct {
			at Position
			e  *Entity
		}
		stack := []next{{e: e}}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !yield(n.at, n.e) {
				return
			}
			if n.e.embedded != nil {
				stack = append(stack, next{Position{Parent: n.e, Depth: n.at.Depth + 1}, n.e.embedded})
			}
			for i := len(n.e.parts) - 1; i >= 0; i-- {
				stack = append(stack, next{Position{Parent: n.e, Depth: n.at.Depth + 1, Index: i}, n.e.parts[i]})
			}
		}
	}
}
