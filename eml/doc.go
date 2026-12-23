// Package eml reads, edits and writes MIME messages (RFC 5322, RFC 2045 to
// 2049, RFC 2231, RFC 6532).
//
// [Parse] and [ParseReaderAt] build a [Message], a tree of [Entity] values that
// keeps every byte of its input: writing an unchanged message reproduces it
// exactly, malformed input included, and editing one header field changes only
// that field. [Reader] and [Writer] do the same as a stream of events, in
// memory that does not grow with the message.
//
// Input is treated as hostile. Reading never fails on malformed content: it
// takes a documented reading and reports an [item.Defect]. [Limits] bound
// nesting, part count and header size. Blanks after a boundary are padding, up
// to 998 of them; a line with more is body text.
//
// A tree built in memory may hold one entity in many places. One that expands
// to more than 10,000 entities, and to more than 16 times the places something
// was added, is refused with a [*item.LimitError] by writing it and by
// [Message.TextBody], [Message.HTMLBody] and [Message.Attachments].
//
// A *Message is an [item.Item].
//
// Delivery status, disposition and feedback reports are read with [FindReport]
// and written with [ReportDraft]. Web pages saved as messages are read with
// [FindMHTML] and written with [MHTMLDraft].
package eml
