package eml

import (
	"strings"
	"unicode/utf8"
)

// URI functions of RFC 3986, as far as resolving the references of a saved web
// page needs them. They keep the text they are given where the RFC does not
// ask for a change.

type uriParts struct {
	scheme, authority, path, query, fragment   string
	hasScheme, hasAuthority, hasQuery, hasFrag bool
}

// URIScheme returns the scheme of an absolute URI in lower case, or "" for a
// relative reference.
func URIScheme(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		switch {
		case s[i] == ':':
			return authLower(s[:i])
		case c >= 'a' && c <= 'z':
		case i > 0 && (s[i] >= '0' && s[i] <= '9' || s[i] == '+' || s[i] == '-' || s[i] == '.'):
		default:
			return ""
		}
	}
	return ""
}

func splitURI(s string) (u uriParts) {
	if scheme := URIScheme(s); scheme != "" {
		u.scheme, u.hasScheme = s[:len(scheme)], true
		s = s[len(scheme)+1:]
	}
	s, u.fragment, u.hasFrag = strings.Cut(s, "#")
	s, u.query, u.hasQuery = strings.Cut(s, "?")
	if strings.HasPrefix(s, "//") {
		u.hasAuthority = true
		s = s[2:]
		if i := strings.IndexByte(s, '/'); i >= 0 {
			u.authority, s = s[:i], s[i:]
		} else {
			u.authority, s = s, ""
		}
	}
	u.path = s
	return u
}

func (u uriParts) String() string {
	var b strings.Builder
	if u.hasScheme {
		b.WriteString(u.scheme + ":")
	}
	if u.hasAuthority {
		b.WriteString("//" + u.authority)
	}
	b.WriteString(u.path)
	if u.hasQuery {
		b.WriteString("?" + u.query)
	}
	if u.hasFrag {
		b.WriteString("#" + u.fragment)
	}
	return b.String()
}

// removeDotSegments is RFC 3986 section 5.2.4, in one pass.
func removeDotSegments(p string) string {
	if !strings.Contains(p, ".") {
		return p
	}
	rooted := strings.HasPrefix(p, "/")
	segments := strings.Split(p, "/")
	if rooted {
		segments = segments[1:]
	}
	out := segments[:0]
	last := len(segments) - 1
	trailing := false
	for i, s := range segments {
		switch s {
		case ".":
			trailing = i == last
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			trailing = i == last
		default:
			out = append(out, s)
		}
	}
	r := strings.Join(out, "/")
	if rooted {
		r = "/" + r
	}
	if trailing && len(out) > 0 {
		r += "/"
	}
	return r
}

// ResolveURI resolves a reference against a base URI (RFC 3986 section 5.2,
// the strict form).
func ResolveURI(base, reference string) string {
	b, r := splitURI(base), splitURI(reference)
	t := r
	switch {
	case r.hasScheme:
		t.path = removeDotSegments(r.path)
		return t.String()
	case r.hasAuthority:
		t.path = removeDotSegments(r.path)
	default:
		t.authority, t.hasAuthority = b.authority, b.hasAuthority
		switch {
		case r.path == "":
			t.path = b.path
			if !r.hasQuery {
				t.query, t.hasQuery = b.query, b.hasQuery
			}
		case strings.HasPrefix(r.path, "/"):
			t.path = removeDotSegments(r.path)
		default:
			var merged string
			if b.hasAuthority && b.path == "" {
				merged = "/" + r.path
			} else {
				merged = b.path[:strings.LastIndexByte(b.path, '/')+1] + r.path
			}
			t.path = removeDotSegments(merged)
		}
	}
	t.scheme, t.hasScheme = b.scheme, b.hasScheme
	return t.String()
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10
	}
	return -1
}

func escapeAt(s string, i int) (byte, bool) {
	if s[i] != '%' || i+2 >= len(s) {
		return 0, false
	}
	h, l := unhex(s[i+1]), unhex(s[i+2])
	return byte(h<<4 | l), h >= 0 && l >= 0
}

// UnescapeURI decodes the percent escapes of s (RFC 3986 section 2.1). An
// escape that is not well formed stays as written. The result is UTF-8 only
// when the escaped bytes are.
func UnescapeURI(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if c, ok := escapeAt(s, i); ok {
			out = append(out, c)
			i += 2
			continue
		}
		out = append(out, s[i])
	}
	return string(out)
}

const upperHex = "0123456789ABCDEF"

// normalizeEscapes writes escapes in upper case, decodes those of unreserved
// characters and escapes what may not stand in a URI (RFC 3986 section 6.2.2).
func normalizeEscapes(s string) string {
	var out strings.Builder
	escape := func(c byte) {
		out.Write([]byte{'%', upperHex[c>>4], upperHex[c&15]})
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if d, ok := escapeAt(s, i); ok {
			if isUnreserved(d) {
				out.WriteByte(d)
			} else {
				escape(d)
			}
			i += 2
			continue
		}
		if c <= ' ' || c >= utf8.RuneSelf || c == 0x7F || strings.IndexByte("\"<>\\^`{|}", c) >= 0 {
			escape(c)
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

func isUnreserved(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z' || strings.IndexByte("-._~", c) >= 0
}

// NormalizeURI returns a form of u for comparison: scheme and host in lower
// case, default ports and dot segments removed, percent escapes in one form and
// without the fragment.
func NormalizeURI(u string) string {
	p := splitURI(u)
	p.hasFrag = false
	p.scheme = authLower(p.scheme)
	if p.hasAuthority {
		userinfo, host := "", p.authority
		if i := strings.LastIndexByte(host, '@'); i >= 0 {
			userinfo, host = host[:i+1], host[i+1:]
		}
		host = authLower(host)
		port := map[string]string{"http": ":80", "https": ":443", "ftp": ":21"}[p.scheme]
		if port != "" {
			host = strings.TrimSuffix(host, port)
		}
		host = strings.TrimSuffix(host, ":")
		p.authority = normalizeEscapes(userinfo) + normalizeEscapes(host)
		if p.path == "" {
			p.path = "/"
		}
	}
	p.path = normalizeEscapes(p.path)
	if p.hasScheme || p.hasAuthority {
		p.path = removeDotSegments(p.path)
	}
	p.query = normalizeEscapes(p.query)
	return p.String()
}
