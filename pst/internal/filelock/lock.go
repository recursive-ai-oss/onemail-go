// Package filelock opens store files so that a writer has them to itself.
package filelock

import "errors"

// ErrLocked is returned when the file is open in a way that excludes this one.
var ErrLocked = errors.New("pst: file is in use")
