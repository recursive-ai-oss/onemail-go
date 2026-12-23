// Package display turns mail into HTML that can be shown in a page, and into
// plain text.
//
// [Sanitize] rewrites the HTML of one body. [Render] builds a whole message
// view over any [item.Item]: header block, best body with its "cid:" images
// inlined, and attachment list. [Cards] makes the calendar card of an
// invitation. [Text] and [FromText] convert between HTML and plain text.
//
// # How the sanitiser works
//
// The input is parsed as a browser parses it and the output is written from the
// tree, element by element, from lists of what is allowed. Nothing is copied
// through as markup: names are checked, values are escaped and CSS is parsed
// and written again. The output is then parsed and written once more until it
// no longer changes, so that a second parse cannot give it another meaning.
//
// # Threat model
//
// The library, the host page, the options and the caller's functions are
// trusted. The HTML, its CSS and URLs, attachment bytes, names and types, and
// the text of a body are not. For that input the output
//
//   - holds no script, event handler, frame, plug-in, form, SVG or MathML;
//   - loads nothing from the network unless the options allow it;
//   - cannot restyle or cover the host page: rules are confined to a clipping
//     box and the message's ids and classes are prefixed with "om-".
//
// Not covered: whether the sender is who they claim to be, misleading link
// text, visual imitation inside the message's box, and whatever the caller's
// policy or functions allow. A body can draw something that looks like a
// header block or an attachment list below the real one.
//
// Messages that share a page are not isolated from each other: the rules of
// each apply to every message's box, so one can hide or restyle another, and
// their ids and class names can collide.
//
// Show the output, as UTF-8, in an iframe with the sandbox attribute (without
// allow-scripts and allow-same-origin) or a web view with script off, one
// message per document, and add a Content-Security-Policy as a second line of
// defence. Insert it only as the content of an element such as a div, not
// directly inside a table or tr element, where a browser moves parts of it out.
// The box holds on screen; printing is the browser's or engine's work, and
// this package cannot say how it clips a box that is cut over several pages.
// Package render lays a message out as pages.
package display
