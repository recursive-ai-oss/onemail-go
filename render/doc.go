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
