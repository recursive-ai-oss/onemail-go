package eml

import "recursiveai.org/go/onemail/item"

// A parsed tree holds each entity once. A tree built in memory can hold one
// entity in many places, and a few of those inside each other stand for more
// entities than any output could take: each level of "two of the level below"
// doubles it. Walks that collect or write a whole tree refuse one that expands
// to more than sharedFloor entities and to more than sharedFactor times the
// places the caller put something in.
const (
	sharedFloor  = 10_000
	sharedFactor = 16
)

// checkShared returns a *item.LimitError when the tree at e expands too far.
// It looks at each entity once.
func (e *Entity) checkShared() error {
	// size is the entities below and including one, each counted as often as it
	// is reached; it stops growing at most, far above any limit used here.
	const most = 1 << 40
	type visit struct {
		e    *Entity
		done bool
	}
	size := map[*Entity]int64{}
	places := int64(1)
	for stack := []visit{{e: e}}; len(stack) > 0; {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if v.done {
			n := int64(1)
			if v.e.embedded != nil {
				n = min(n+size[v.e.embedded], most)
			}
			for _, p := range v.e.parts {
				n = min(n+size[p], most)
			}
			size[v.e] = n
			continue
		}
		if _, seen := size[v.e]; seen {
			continue
		}
		// The tree has no cycles, so the mark is replaced before it is read.
		size[v.e] = 0
		stack = append(stack, visit{v.e, true})
		if v.e.embedded != nil {
			places++
			stack = append(stack, visit{e: v.e.embedded})
		}
		for _, p := range v.e.parts {
			places++
			stack = append(stack, visit{e: p})
		}
	}
	if allowed := max(sharedFloor, sharedFactor*places); size[e] > allowed {
		return &item.LimitError{Limit: "shared entities", Max: allowed}
	}
	return nil
}

// entities collects [Entity.All], or fails as checkShared does.
func (e *Entity) entities() ([]*Entity, error) {
	var list []*Entity
	for x := range e.All() {
		if len(list) == sharedFloor {
			if err := e.checkShared(); err != nil {
				return nil, err
			}
		}
		list = append(list, x)
	}
	return list, nil
}

// distinct is each entity of the tree once, in the order of first being met.
func (e *Entity) distinct() []*Entity {
	var list []*Entity
	seen := map[*Entity]bool{}
	for stack := []*Entity{e}; len(stack) > 0; {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[x] {
			continue
		}
		seen[x] = true
		list = append(list, x)
		if x.embedded != nil {
			stack = append(stack, x.embedded)
		}
		for i := len(x.parts) - 1; i >= 0; i-- {
			stack = append(stack, x.parts[i])
		}
	}
	return list
}
