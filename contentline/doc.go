// Package contentline reads, edits and writes the line format shared by
// iCalendar (RFC 5545) and vCard (RFC 2426, RFC 6350 and vCard 2.1), and
// converts it to and from the JSON and XML forms jCal, jCard, xCal and xCard
// (RFC 7265, RFC 7095, RFC 6321, RFC 6351).
//
// There are two ways in. [Reader] is a forward-only scan that yields one
// logical line at a time with its bytes and offsets. [Parse] builds a
// [Document], a tree of [Component] and [Property] values that keeps every
// byte of its input: writing an unchanged document reproduces it exactly,
// malformed input included, and editing one property changes only its line.
//
// The typed views are in the calendar and contact packages. This package holds
// the value types both use: [Time], [Duration], [Period], [UTCOffset], [Rule]
// and [PartialDate].
//
// Input is treated as hostile. Reading never fails on malformed content: it
// takes a documented reading and reports an item.Defect. [Limits] bound line
// length, nesting and counts, and nothing that exceeds a limit is lost.
package contentline
