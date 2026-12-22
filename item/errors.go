package item

import "errors"

// ErrFormat is matched by every format package's error for input that is not
// in its format, such as msg.ErrFormat.
var ErrFormat = errors.New("onemail: not in the expected format")

// ErrUnsupportedFormat reports a format a call cannot read or write. The error
// that matches it is a [*FormatError].
var ErrUnsupportedFormat = errors.New("onemail: unsupported format")

// FormatError names the format that was refused.
type FormatError struct {
	// Format is what was recognised or asked for; "" when nothing was
	// recognised.
	Format Format
	// Err is the error of the reader that tried the input, or nil.
	Err error
}

// Error names the format, and gives the reader's error if there is one.
func (e *FormatError) Error() string {
	s := "onemail: unrecognised format"
	if e.Format != "" {
		s = "onemail: unsupported format " + string(e.Format)
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap makes the error match [ErrUnsupportedFormat], and returns Err.
func (e *FormatError) Unwrap() []error {
	if e.Err == nil {
		return []error{ErrUnsupportedFormat}
	}
	return []error{ErrUnsupportedFormat, e.Err}
}
