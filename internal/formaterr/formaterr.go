// Package formaterr makes the "not this format" errors of the format packages.
package formaterr

import "recursiveai.org/go/onemail/item"

type formatError struct{ text string }

func (e *formatError) Error() string { return e.text }

func (e *formatError) Unwrap() error { return item.ErrFormat }

// New returns a distinct error that matches [item.ErrFormat].
func New(text string) error { return &formatError{text} }
