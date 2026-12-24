// Package render turns a message, or any other [item.Item], into a PDF or into
// PNG pages.
//
// What is drawn is the view [display.Render] makes: the header block, what
// display.WithCard adds, the sanitised body and the attachment list, with the
// message's own images in place. The layout engine is
// recursiveai.org/go/onerender: no browser and no native code.
//
//	res, err := render.PDF(w, message)
//
// # The body stays in its place
//
// The header block and what display.WithCard adds come before the body, the
// attachment list after it, and nothing in the body's markup or style sheets
// paints over them or beside them: the body is clipped to its own box on every
// page it runs over. A body can still draw something that looks like a header
// block or a list below the real header, or on a later page, and a very tall
// one puts the attachment list on a later page, which the page limits may
// leave out. The real header block is always first.
//
// Table header and footer rows are repeated on the pages a long table runs
// over, as browsers print them. A header or footer taller than a quarter of the
// page is drawn once, where it stands, so that rows of the sender's choosing
// cannot push the header block off the first page or the attachment list out of
// the document. Repeated rows make a document longer, which counts against the
// page limits.
//
// A page holds one message. To combine messages, render each on its own and
// join the results.
//
// This holds for [PDF] and [PNG]. The document that [HTML] returns carries the
// same style sheet, but how it is printed is up to what prints it.
//
// # Nothing is fetched
//
// The package never opens a connection or a file for a message. Images carried
// by the message are drawn from it; any other address is asked of the function
// given to [WithResources] and of nothing else. With the default display
// policy remote references are removed before layout, so nothing is asked at
// all; [display.AllowRemoteContent], passed through [WithDisplay], lets them
// reach the caller's function.
//
// # Hostile input
//
// The sanitiser's limits bound what is laid out, [Limits] bound the pages, the
// image pixels and the time, and a render that cannot finish within them fails
// with an error that wraps [item.ErrLimit].
//
// # Fonts
//
// Unless [WithFonts] gives a set, text is drawn with every onerender font
// package the program imports. The default Latin, Greek and Cyrillic faces are
// always among them; importing a CJK or emoji font package adds those scripts.
// A character that no font has is not drawn, and is reported in
// [Result.Diagnostics].
package render
