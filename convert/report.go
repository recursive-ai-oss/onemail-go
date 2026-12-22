package convert

import "recursiveai.org/go/onemail/internal/losslog"

// reporter gathers the report of one conversion.
type reporter struct{ losslog.Log }
