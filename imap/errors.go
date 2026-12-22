package imap

import (
	"errors"
	"fmt"
)

// ErrArgument reports an argument that cannot be sent as the grammar requires,
// such as one holding CR, LF or NUL. Nothing has been written.
var ErrArgument = errors.New("onemail: argument cannot be sent safely")

func argumentError(why string) error { return fmt.Errorf("%w: %s", ErrArgument, why) }
