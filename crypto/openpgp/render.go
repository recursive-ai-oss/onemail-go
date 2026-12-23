package openpgp

import "recursiveai.org/go/onemail/display"

// Render shows an opened message as HTML: the block of [StatusHTML] above what
// [display.Render] makes of [Result.Message] with the options. It is the one
// call that cannot put content the signature does not cover under a status
// that says all is well. A message without OpenPGP is shown as it is, with no
// block, and a nil result gives an empty view.
//
// The status block is in View.HTML ahead of the message. Show the whole where
// the caller's own page tells the two apart, or call [StatusHTML] and
// [display.Render] on [Result.Message] to put them in separate places. The
// errors are those of [display.Render].
func Render(r *Result, opts ...display.Option) (display.View, error) {
	if r == nil {
		return display.View{}, nil
	}
	m := r.source
	if r.IsOpenPGP() {
		m = r.shown
	}
	if m == nil {
		return display.View{}, nil
	}
	v, err := display.Render(m, opts...)
	if err != nil {
		return display.View{}, err
	}
	block := StatusHTML(r)
	v.HTML = block + v.HTML
	v.BodyStart += len(block)
	v.BodyEnd += len(block)
	return v, nil
}
