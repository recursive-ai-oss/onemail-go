package mbox

import "recursiveai.org/go/onemail/item"

// Family is the defect family of everything this package reports.
const Family item.Family = "mbox"

// The defects. A list cut at Limits.MaxDefects ends with
// [item.DefectLimitExceeded].
const (
	// DefectPreamble: there are bytes before the first envelope line.
	DefectPreamble item.Code = "preamble-before-first-message"
	// DefectMissingSeparatorLine: an envelope line follows a message without
	// an empty line between them.
	DefectMissingSeparatorLine item.Code = "missing-separator-line"
	// DefectAmbiguousFromLine: a line starting "From " has no date and time
	// and was taken as text.
	DefectAmbiguousFromLine item.Code = "ambiguous-from-line"
	// DefectContentLengthMismatch: a Content-Length does not lead to the end
	// of the message and was ignored.
	DefectContentLengthMismatch item.Code = "content-length-mismatch"
	// DefectAmbiguousContentLength: the header states two lengths; the first
	// is used.
	DefectAmbiguousContentLength item.Code = "ambiguous-content-length"
	// DefectOverlongEnvelopeLine: an envelope line is longer than
	// Limits.MaxEnvelopeLineBytes.
	DefectOverlongEnvelopeLine item.Code = "overlong-envelope-line"
)
