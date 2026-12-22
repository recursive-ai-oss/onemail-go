// Package memo lets a typed view keep what it derived from a content line
// component until the component changes.
package memo

import "sync/atomic"

// Of returns the slot of a *contentline.Component. The component empties it
// whenever its own lines change. Package contentline sets Of.
var Of func(component any) *atomic.Pointer[any]
