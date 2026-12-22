package item

import (
	"errors"
	"strconv"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// ErrLimit is matched by errors.Is for every [LimitError].
var ErrLimit = errors.New("onemail: limit exceeded")

// LimitError reports that reading or writing stopped at a resource limit.
//
// Readers that can stop safely do not return it: they keep what is beyond the
// limit unparsed and report a defect. It is returned where nothing sensible can
// be handed back, such as content that would expand without bound.
type LimitError struct {
	// Limit names the limit, such as "decompressed size".
	Limit string
	// Max is the largest value that was accepted.
	Max int64
}

// Error returns the limit and its value.
func (e *LimitError) Error() string {
	return "onemail: " + e.Limit + " limit exceeded (" + itoa(e.Max) + ")"
}

// Unwrap returns [ErrLimit].
func (e *LimitError) Unwrap() error { return ErrLimit }
