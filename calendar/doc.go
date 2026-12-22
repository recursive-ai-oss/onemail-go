// Package calendar reads, edits and writes iCalendar data (RFC 5545, with the
// RFC 7986 properties), expands recurrences, resolves time zones and finds the
// calendar parts of messages (RFC 5546 and RFC 6047).
//
// [Parse] builds a [Calendar] over a contentline.Document, which keeps every
// byte: an unchanged calendar writes back exactly as read. A [Component] is a
// typed view of one BEGIN/END block and is an item.Item. Its accessors read
// the tree on each call; a property that is absent or cannot be read gives the
// zero value and stays in the tree.
//
// [Calendar.Expand] turns RRULE, RDATE, EXDATE, EXRULE and overrides into
// occurrences.
//
// # Time zones
//
// A TZID is looked up in the file's VTIMEZONE components first, then as a UTC
// name, then in the IANA database that time.LoadLocation finds, and as a
// Windows zone name. This package does not import time/tzdata: on a system
// without a zone database, such as most Windows installations, import it in
// your program. A TZID that cannot be resolved leaves its times as wall-clock
// times with no instant, and is reported as a defect. A zone of the database is
// read once and kept while the program runs.
//
// The jCal and xCal forms are in the contentline package.
package calendar
