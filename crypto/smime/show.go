package smime

import (
	"slices"

	"recursiveai.org/go/onemail/crypto/internal/show"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
)

// Message is what to show: the protected content under the message's header
// fields. Fields that the content carries are not taken, except when
// [Result.Verify] succeeds and the content says it repeats the message's (a
// signed message/rfc822, or RFC 9788): then those are shown, and the outer
// display fields it does not repeat are left out. When a signature does not
// hold it is built from [Result.Unverified] under the message's own fields.
// When there is no content, as after a failed decryption, it has the header
// fields and an empty body. It is nil only for a message that is not S/MIME,
// unlike Content and Unverified, so show this, or use [Render].
// It may read the memory of [Layer.Covered] and of the content, so those bytes
// must not be modified.
func (r *Result) Message() *eml.Message { return r.shown }

// build makes what [Result.Message] returns.
func (r *Result) build() {
	r.shown, r.headersShown = nil, false
	if !r.IsSMIME() || r.source == nil {
		return
	}
	content := r.Content
	if content == nil {
		content = r.Unverified
	}
	if content == nil {
		r.shown = show.HeadersOnly(r.source.Root)
		return
	}
	var protected *eml.Entity
	var replaced, dropped []string
	if r.Content != nil && r.Verify() == nil && show.Marked(content) {
		// HP-Outer records what was written outside (RFC 9788 section 2.2).
		replaced = slices.DeleteFunc(headerNames(show.HeaderEntity(content)), func(n string) bool { return n == "hp-outer" })
	}
	if len(replaced) > 0 {
		protected = show.HeaderEntity(content)
		// The protected fields may be many: they are looked up in a set.
		set := make(map[string]bool, len(replaced))
		for _, n := range replaced {
			set[n] = true
		}
		for f := range r.source.Root.Header.All() {
			n := lower(f.Name())
			if slices.Contains(show.Displayed, n) && !set[n] && !slices.Contains(dropped, n) {
				dropped = append(dropped, n)
			}
		}
	}
	if r.shown = show.Message(r.source.Root, content, r.contentSource, protected, replaced, dropped); r.shown == nil {
		r.shown = show.HeadersOnly(r.source.Root)
		return
	}
	r.headersShown = protected != nil
}

// Render shows an opened message as HTML: the block of [StatusHTML] above what
// [display.Render] makes of [Result.Message] with the options. It is the one
// call that cannot put content the signature does not cover under a status
// that says all is well. A message without S/MIME is shown as it is, with no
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
	if r.IsSMIME() {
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
