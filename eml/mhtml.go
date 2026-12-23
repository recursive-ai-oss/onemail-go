package eml

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
)

// Defects of saved web pages (RFC 2557).
const (
	DefectMHTMLStartNotFound               item.Code = "mhtml-start-not-found"
	DefectAmbiguousMHTMLDuplicateLocation  item.Code = "ambiguous-mhtml-duplicate-location"
	DefectAmbiguousMHTMLDuplicateContentID item.Code = "ambiguous-mhtml-duplicate-content-id"
)

// maxURI bounds the locations and bases read from a page. Every part's location
// is resolved against a base, so a long one would be copied once for each part.
const maxURI = 8 << 10

// noBase is the base of last resort (RFC 2557 section 5).
const noBase = "thismessage:/"

// Resource is one part of a saved web page.
type Resource struct {
	// ContentID is without angle brackets, or "".
	ContentID string
	// ContentLocation is the location as written, folds removed, or "".
	ContentLocation string
	// AbsoluteLocation is ContentLocation resolved against its base, or "".
	AbsoluteLocation string
	// MediaType is in lower case.
	MediaType string
	// Entity holds the bytes: see Entity.Content, which is nil for a multipart.
	Entity *Entity

	// base is what references made by this resource resolve against, and
	// normal is AbsoluteLocation as NormalizeURI writes it.
	base, normal string
}

// MHTML is a view of a web page saved as a message: a multipart/related (RFC
// 2387) or a lone HTML part with a Content-Location. It reads the tree and
// changes nothing; edits made afterwards are not seen.
type MHTML struct {
	// Entity is the multipart/related or the HTML part.
	Entity *Entity
	// Start is the start parameter as written, or "".
	Start string
	// BaseURI is what the root's references resolve against.
	BaseURI string
	// Root is the page itself; nil when there is no part.
	Root      *Resource
	Resources []*Resource
	Defects   []item.Defect

	messageID string
	// outer are the enclosing multipart/related entities, nearest first, which
	// a reference not found here is looked up in.
	outer []*MHTML
	// lookup is made from Resources when a reference is first resolved.
	lookup *resourceIndex
}

// resourceIndex gives the first of Resources under each of its names.
type resourceIndex struct {
	absolute, written, normal, id, foldedID map[string]int
}

func (m *MHTML) index() *resourceIndex {
	if m.lookup != nil {
		return m.lookup
	}
	x := &resourceIndex{map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}}
	first := func(names map[string]int, name string, i int) {
		if _, ok := names[name]; !ok {
			names[name] = i
		}
	}
	for i, r := range m.Resources {
		if r.AbsoluteLocation != "" {
			first(x.absolute, r.AbsoluteLocation, i)
			first(x.written, r.ContentLocation, i)
			first(x.normal, r.normal, i)
		}
		first(x.id, r.ContentID, i)
		first(x.foldedID, authLower(r.ContentID), i)
	}
	m.lookup = x
	return x
}

// mhtmlScope is what an entity takes from those around it.
type mhtmlScope struct {
	base      string
	messageID string
	outer     []*MHTML
}

// MHTMLOf returns the view of e, and false when e is neither a
// multipart/related nor an HTML part with a Content-Location.
func MHTMLOf(e *Entity) (*MHTML, bool) {
	t := e.mediaType()
	_, located := e.Header.Lookup("Content-Location")
	if !(t == "multipart/related" && e.kind == KindMultipart) && !(t == "text/html" && e.kind == KindLeaf && located) {
		return nil, false
	}
	return newMHTML(e, scopeOf(mhtmlScope{}, nil, e)), true
}

// FindMHTML returns the view of the first multipart/related in e, in document
// order, or of e itself when it is an HTML part with a Content-Location. The
// entities around the one found give it their base and their resources.
func FindMHTML(e *Entity) (*MHTML, bool) {
	type node struct {
		e     *Entity
		scope mhtmlScope
		// parent is the enclosing entity.
		parent *node
	}
	stack := []*node{{e: e, scope: scopeOf(mhtmlScope{}, nil, e)}}
	// A built tree may hold an entity in many places; where it holds no
	// multipart/related once, it holds none the next time.
	seen := map[*Entity]bool{}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[n.e] {
			continue
		}
		seen[n.e] = true
		if t := n.e.mediaType(); t == "multipart/related" && n.e.kind == KindMultipart {
			var around []*Entity
			for p := n.parent; p != nil; p = p.parent {
				if t := p.e.mediaType(); t == "multipart/related" {
					around = append(around, p.e)
				}
			}
			scope := n.scope
			for _, o := range around {
				scope.outer = append(scope.outer, newMHTML(o, scope))
			}
			return newMHTML(n.e, scope), true
		}
		var children []*Entity
		switch n.e.kind {
		case KindMultipart:
			children = n.e.parts
		case KindMessage:
			if n.e.embedded != nil {
				children = []*Entity{n.e.embedded}
			}
		}
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, &node{children[i], scopeOf(n.scope, n.e, children[i]), n})
		}
	}
	return MHTMLOf(e)
}

// scopeOf adds to the scope around an entity what its own header says.
func scopeOf(around mhtmlScope, parent, e *Entity) mhtmlScope {
	s := around
	if parent == nil {
		s.base = noBase
	}
	// An embedded message's identifier takes over from the outer one.
	if parent == nil || parent.kind == KindMessage {
		if f, ok := e.Header.Lookup("Message-ID"); ok {
			if ids := f.IDs(); len(ids) > 0 {
				s.messageID = ids[0]
			}
		}
	}
	s.base = entityBase(e, s.base)
	return s
}

// entityBase is the base an entity states, or else the one around it (RFC 2557
// section 5): the older Content-Base, then an absolute Content-Location.
func entityBase(e *Entity, around string) string {
	for _, name := range []string{"Content-Base", "Content-Location"} {
		if u := headerURI(e, name); URIScheme(u) != "" {
			return u
		}
	}
	return around
}

// headerURI reads a URI field: folding white space is not part of it (RFC 2557
// section 4.4), and non-ASCII text may be in encoded words. A URI longer than
// maxURI is read as absent.
func headerURI(e *Entity, name string) string {
	f, ok := e.Header.Lookup(name)
	if !ok {
		return ""
	}
	raw := f.Raw()
	if len(raw) > maxURI {
		return ""
	}
	out := make([]byte, 0, len(raw))
	folded := false
	for _, c := range raw {
		switch {
		case c == '\r' || c == '\n':
			folded = true
		case folded && (c == ' ' || c == '\t'):
		default:
			folded = false
			out = append(out, c)
		}
	}
	s := strings.Trim(string(out), " \t")
	if strings.HasPrefix(s, "=?") || !utf8.ValidString(s) {
		s, _ = DecodeWords([]byte(s))
	}
	return s
}

func newResource(e *Entity, around string) *Resource {
	r := &Resource{ContentID: e.ContentID(), ContentLocation: headerURI(e, "Content-Location"), Entity: e}
	r.MediaType = e.mediaType()
	r.base = entityBase(e, around)
	if r.ContentLocation != "" {
		// The location is not the base of itself.
		own := around
		if u := headerURI(e, "Content-Base"); URIScheme(u) != "" {
			own = u
		}
		r.AbsoluteLocation = ResolveURI(own, r.ContentLocation)
		r.normal = NormalizeURI(r.AbsoluteLocation)
	}
	return r
}

func newMHTML(e *Entity, scope mhtmlScope) *MHTML {
	m := &MHTML{Entity: e, BaseURI: scope.base, messageID: scope.messageID, outer: scope.outer}
	if e.kind != KindMultipart {
		m.Root = newResource(e, scope.base)
		m.Resources = []*Resource{m.Root}
		m.BaseURI = m.Root.base
		return m
	}
	_, params := e.ContentType()
	m.Start = params.Get("start")
	locations, ids := map[string]bool{}, map[string]bool{}
	defect := func(code item.Code, x *Entity) {
		if !slices.ContainsFunc(m.Defects, func(d item.Defect) bool { return d.Code == code }) {
			at, _ := x.Range()
			m.Defects = append(m.Defects, item.Defect{Family: Family, Code: code, Offset: at})
		}
	}
	start := strings.Trim(m.Start, "<> \t")
	for _, p := range e.parts {
		r := newResource(p, scope.base)
		m.Resources = append(m.Resources, r)
		if r.AbsoluteLocation != "" {
			if locations[r.normal] {
				defect(DefectAmbiguousMHTMLDuplicateLocation, p)
			}
			locations[r.normal] = true
		}
		if r.ContentID != "" {
			if ids[r.ContentID] {
				defect(DefectAmbiguousMHTMLDuplicateContentID, p)
			}
			ids[r.ContentID] = true
			if m.Root == nil && r.ContentID == start {
				m.Root = r
			}
		}
	}
	if m.Root == nil && len(m.Resources) > 0 {
		if start != "" {
			defect(DefectMHTMLStartNotFound, e)
		}
		m.Root = m.Resources[0]
	}
	if m.Root != nil {
		m.BaseURI = m.Root.base
	}
	return m
}

// ResolveURI returns the absolute form of a reference found in the page.
// htmlBase is the base the page itself states, as in a base element, or "";
// without one the base is BaseURI. "cid:" and "mid:" references are returned as
// they are.
func (m *MHTML) ResolveURI(reference, htmlBase string) string {
	reference = strings.Trim(reference, " \t\r\n")
	switch URIScheme(reference) {
	case "cid", "mid":
		return reference
	}
	base := m.BaseURI
	if htmlBase = strings.Trim(htmlBase, " \t\r\n"); htmlBase != "" {
		base = ResolveURI(base, htmlBase)
	}
	return ResolveURI(base, reference)
}

// Resolve returns the resource a reference in the page names (RFC 2557 section
// 8, RFC 2392). A location is matched exactly first, then after NormalizeURI;
// "cid:" matches a Content-ID only, exactly first and then ignoring ASCII
// case. What is not here is looked for in the enclosing multipart/related
// entities. Where two resources match, the first wins.
func (m *MHTML) Resolve(reference, htmlBase string) (*Resource, bool) {
	reference = strings.Trim(reference, " \t\r\n")
	target := m.ResolveURI(reference, htmlBase)
	var find func(x *resourceIndex) (int, bool)
	switch URIScheme(reference) {
	case "cid":
		find = findContentID(UnescapeURI(reference[len("cid:"):]))
	case "mid":
		message, id, _ := strings.Cut(reference[len("mid:"):], "/")
		if id != "" && UnescapeURI(message) == m.messageID {
			find = findContentID(UnescapeURI(id))
		}
	default:
		normal := NormalizeURI(target)
		find = func(x *resourceIndex) (int, bool) {
			i, ok := x.absolute[target]
			if k, too := x.written[reference]; too && (!ok || k < i) {
				i, ok = k, true
			}
			if !ok {
				i, ok = x.normal[normal]
			}
			return i, ok
		}
	}
	if find == nil {
		return nil, false
	}
	for at, n := m, 0; ; n++ {
		if i, ok := find(at.index()); ok {
			return at.Resources[i], true
		}
		if n == len(m.outer) {
			return nil, false
		}
		at = m.outer[n]
	}
}

func findContentID(id string) func(*resourceIndex) (int, bool) {
	if id == "" {
		return nil
	}
	return func(x *resourceIndex) (int, bool) {
		if i, ok := x.id[id]; ok {
			return i, true
		}
		i, ok := x.foldedID[authLower(id)]
		return i, ok
	}
}

// MHTMLResource is a file a new page refers to.
type MHTMLResource struct {
	// ContentType is the media type; application/octet-stream when empty.
	ContentType string
	// Location is the URI the page refers to it by, and ContentID the name a
	// "cid:" reference uses. Either may be empty.
	Location, ContentID string
	// Content is read when the message is written.
	Content item.Content
}

// MHTMLDraft describes a web page to save as a message. Only what is given is
// written: a saved page is not mail, so no date or identifier is made up.
type MHTMLDraft struct {
	Subject string
	From    []Address
	Date    time.Time
	// HTML is the page, written as UTF-8. Location is the URI it was saved
	// from, and ContentID, when given, is named by the start parameter.
	HTML                string
	Location, ContentID string
	Resources           []MHTMLResource
	// Boundary is the multipart boundary; a random one when empty.
	Boundary string
}

// Message builds the multipart/related message. It returns ErrInvalidHeader
// when a value cannot be written, such as one holding a line break.
func (d *MHTMLDraft) Message() (*Message, error) {
	root, err := NewPart("text/html; charset=utf-8", item.Bytes([]byte(d.HTML)))
	if err != nil {
		return nil, err
	}
	if err := setResourceNames(root, d.Location, d.ContentID); err != nil {
		return nil, err
	}
	parts := []*Entity{root}
	for _, r := range d.Resources {
		t := r.ContentType
		if t == "" {
			t = "application/octet-stream"
		}
		p, err := NewPart(t, r.Content)
		if err != nil {
			return nil, err
		}
		if err := setResourceNames(p, r.Location, r.ContentID); err != nil {
			return nil, err
		}
		parts = append(parts, p)
	}
	e, err := NewMultipart("related", parts...)
	if err != nil {
		return nil, err
	}
	params := Params{{Name: "boundary", Value: e.boundary}}
	if d.ContentID != "" {
		params = append(params, Param{Name: "start", Value: "<" + d.ContentID + ">"})
	}
	params = append(params, Param{Name: "type", Value: "text/html"})
	value, err := FormatParameters("multipart/related", params)
	if err != nil {
		return nil, err
	}
	var h Header
	if d.Subject != "" {
		if !safeValue(d.Subject) {
			return nil, ErrInvalidHeader
		}
		if err := h.Set("Subject", d.Subject); err != nil {
			return nil, err
		}
	}
	if len(d.From) > 0 {
		if err := h.SetAddresses("From", d.From...); err != nil {
			return nil, err
		}
	}
	if !d.Date.IsZero() {
		if err := h.SetDate("Date", d.Date); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(h.Add("MIME-Version", "1.0"), h.Add("Content-Type", value)); err != nil {
		return nil, err
	}
	e.Header = h
	e.Header.changed = true
	if d.Boundary != "" {
		if err := e.SetBoundary(d.Boundary); err != nil {
			return nil, err
		}
	}
	return NewMessage(e), nil
}

func setResourceNames(e *Entity, location, contentID string) error {
	if location != "" {
		if !safeValue(location) {
			return ErrInvalidHeader
		}
		if err := e.Header.Add("Content-Location", normalizeLocation(location)); err != nil {
			return err
		}
	}
	if contentID != "" {
		if strings.ContainsAny(contentID, " \t\r\n<>\x00") {
			return ErrInvalidHeader
		}
		return e.Header.Add("Content-ID", "<"+contentID+">")
	}
	return nil
}

// normalizeLocation escapes the blanks, controls and non-ASCII bytes of a
// location, which a header field would not keep.
func normalizeLocation(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c >= 0x7F {
			out.Write([]byte{'%', upperHex[c>>4], upperHex[c&15]})
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}
