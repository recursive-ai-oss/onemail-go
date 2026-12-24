// Package brief cuts a name read from a file for use in a report. Reports
// repeat a name for every property and every loss that concerns it, so a long
// one would be copied without bound.
package brief

import "unicode/utf8"

// maxName is longer than any property name Outlook or a mail header uses.
const maxName = 256

// Name returns s, or its start and an ellipsis when it is longer than a report
// should repeat.
func Name(s string) string {
	if len(s) <= maxName {
		return s
	}
	n := maxName
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
