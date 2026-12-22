// Package losslog gathers a loss report.
package losslog

import "recursiveai.org/go/onemail/item"

type key struct {
	family     item.Family
	name, path string
	kind       item.LossKind
	code       item.Code
}

// Log gathers losses in the order they are added, each once. The zero Log is
// ready to use.
type Log struct {
	out  item.LossReport
	seen map[key]bool
}

// Add records a loss, unless the same one, whatever its reason, is recorded.
func (g *Log) Add(l item.Loss) {
	k := key{l.Family, l.Name, l.Path, l.Kind, l.Code}
	if g.seen[k] {
		return
	}
	if g.seen == nil {
		g.seen = make(map[key]bool)
	}
	g.seen[k] = true
	g.out = append(g.out, l)
}

// Report returns what was recorded.
func (g *Log) Report() item.LossReport { return g.out }
