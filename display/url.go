package display

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxURL is the longest remote URL or link kept.
const maxURL = 8192

type urlForm uint8

const (
	urlBad      urlForm = iota // unusable, or a scheme that is never kept
	urlRemote                  // http or https with a host
	urlMail                    // mailto or tel
	urlCID                     // cid:
	urlRelative                // no scheme
	urlFragment                // #name
	urlData                    // a base64 raster image
)

// classify cleans a URL as a browser's URL parser does and says what it is. A
// remote URL written "//host" is given the https scheme.
func classify(raw string) (string, urlForm) {
	u := strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' })
	if strings.ContainsAny(u, "\t\n\r") {
		u = strings.Map(func(r rune) rune {
			if r == '\t' || r == '\n' || r == '\r' {
				return -1
			}
			return r
		}, u)
	}
	if u == "" || strings.IndexFunc(u, unwritable) >= 0 {
		return "", urlBad
	}
	if u[0] == '#' {
		return u, urlFragment
	}
	scheme := schemeOf(u)
	switch scheme {
	case "":
		if strings.HasPrefix(u, "//") {
			if hasHost(u[2:]) && len(u) <= maxURL {
				return "https:" + u, urlRemote
			}
			return "", urlBad
		}
		// A backslash is a slash to a browser, so these name a host.
		if u[0] == '\\' || strings.HasPrefix(u, `/\`) {
			return "", urlBad
		}
		return u, urlRelative
	case "http", "https":
		rest := u[len(scheme)+1:]
		if strings.HasPrefix(rest, "//") && hasHost(rest[2:]) && len(u) <= maxURL {
			return u, urlRemote
		}
	case "mailto", "tel":
		if len(u) <= maxURL {
			return u, urlMail
		}
	case "cid":
		return u[4:], urlCID
	case "data":
		if d, ok := rasterData(u); ok {
			return d, urlData
		}
	}
	return "", urlBad
}

// unseen reports a character that would not show as what it is in an address:
// a control or format character (direction overrides among them), an invisible
// or unassigned one, or a space other than U+0020.
func unseen(r rune) bool {
	return r != ' ' && (!unicode.IsGraphic(r) || unicode.IsSpace(r) || r == utf8.RuneError || r == 0x2800 ||
		unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector))
}

// showURL writes a URL or a mail address for a reader, with the characters that
// could disguise it percent-encoded (RFC 3986 section 2.1).
func showURL(u string) string {
	if strings.IndexFunc(u, unseen) < 0 {
		return u
	}
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(u); {
		r, n := utf8.DecodeRuneInString(u[i:])
		if !unseen(r) {
			b.WriteString(u[i : i+n])
			i += n
			continue
		}
		for ; n > 0; n, i = n-1, i+1 {
			b.Write([]byte{'%', digits[u[i]>>4], digits[u[i]&15]})
		}
	}
	return b.String()
}

// schemeOf returns the lower-case scheme, or "" when there is none.
func schemeOf(u string) string {
	for i := 0; i < len(u); i++ {
		c := u[i]
		switch {
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		case c == ':' && i > 0:
			return asciiLower(u[:i])
		default:
			return ""
		}
	}
	return ""
}

func hasHost(rest string) bool {
	if i := strings.IndexAny(rest, `/?#\`); i >= 0 {
		rest = rest[:i]
	}
	rest = rest[strings.LastIndexByte(rest, '@')+1:]
	return rest != "" && rest[0] != ':' && !strings.ContainsAny(rest, " \"<>")
}

// rasterData accepts "data:image/...;base64,..." of the raster types. SVG is
// not one: it is a document that can hold script.
func rasterData(u string) (string, bool) {
	head, body, ok := strings.Cut(u[5:], ",")
	if !ok {
		return "", false
	}
	kind, ok := strings.CutSuffix(asciiLower(head), ";base64")
	if !ok {
		return "", false
	}
	switch kind {
	case "image/png", "image/gif", "image/jpeg", "image/jpg", "image/webp", "image/bmp", "image/avif", "image/x-icon":
	default:
		return "", false
	}
	body = strings.ReplaceAll(body, " ", "")
	for i := 0; i < len(body); i++ {
		c := body[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=') {
			return "", false
		}
	}
	return "data:" + kind + ";base64," + body, true
}

// Schemes that no policy or resolver may return: they run script, read local
// files or start programs.
var deniedSchemes = set(`javascript vbscript livescript file blob filesystem about view-source jar intent res
	mhtml mk ms-msdt search-ms search shell chrome resource moz-extension chrome-extension ms-help its ms-its
	hcp ldap ws wss ftp cid`)

// returned checks a URL that a caller's function gave.
func (s *sanitizer) returned(raw string) (string, bool) {
	u, form := classify(raw)
	switch form {
	case urlRemote, urlMail, urlData:
		return u, true
	case urlRelative, urlFragment:
		return u, !s.o.webOnly
	}
	if s.o.webOnly {
		return "", false
	}
	// A scheme of the host application, which the caller has to name.
	u = strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' })
	scheme := schemeOf(u)
	if scheme == "" || scheme == "data" || scheme == "http" || scheme == "https" || !s.o.schemes[scheme] || deniedSchemes[scheme] ||
		strings.IndexFunc(u, unwritable) >= 0 {
		return "", false
	}
	return u, true
}

// decide asks the policy, which fails closed.
func (s *sanitizer) decide(u string, kind ResourceKind) (d Decision) {
	if s.o.policy == nil {
		return Decision{allow: kind == KindLink || s.o.allowRemote}
	}
	defer func() {
		if recover() != nil {
			d = Block
		}
	}()
	return s.o.policy(Request{u, kind})
}

// remote applies the policy to an http or https URL and reports it.
func (s *sanitizer) remote(u string, kind ResourceKind, where string) (string, bool) {
	d := s.decide(u, kind)
	out, outcome := u, Allowed
	switch {
	case !d.allow:
		outcome = Blocked
	case d.to != "":
		var ok bool
		if out, ok = s.returned(d.to); ok {
			outcome = Rewritten
		} else {
			outcome = Blocked
		}
	}
	s.reference(u, kind, outcome, where)
	if outcome == Blocked {
		s.change(RemoteBlocked, where)
		return "", false
	}
	return out, true
}

func (s *sanitizer) resolve(value string, cid bool, kind ResourceKind) (out string, ok bool) {
	if s.o.resolve == nil {
		return "", false
	}
	defer func() {
		if recover() != nil {
			out, ok = "", false
		}
	}()
	v, ok := s.o.resolve(Reference{value, cid, kind})
	if !ok {
		return "", false
	}
	return s.returned(v)
}

// load decides a URL that would be fetched without a click.
func (s *sanitizer) load(raw string, kind ResourceKind, where string) (string, bool) {
	u, form := classify(raw)
	switch form {
	case urlData:
		return u, true
	case urlRemote:
		if out, ok := s.resolve(u, false, kind); ok {
			return out, true
		}
		return s.remote(u, kind, where)
	case urlCID, urlRelative:
		value := u
		if form == urlCID {
			value = percentDecode(u)
		}
		if out, ok := s.resolve(value, form == urlCID, kind); ok {
			return out, true
		}
		if len(s.res.Unresolved) < s.o.limits.MaxReported {
			if form == urlCID {
				value = "cid:" + value
			}
			s.res.Unresolved = append(s.res.Unresolved, value)
		}
	}
	s.change(URLRejected, where)
	return "", false
}

// link decides the target of an anchor.
func (s *sanitizer) link(raw string) (string, bool) {
	u, form := classify(raw)
	switch form {
	case urlMail:
		return u, true
	case urlRemote:
		return s.remote(u, KindLink, "a href")
	case urlFragment:
		// A bare "#" too: followed in the host's page, it would change that
		// page's location.
		return "#" + namePrefix + u[1:], true
	}
	s.change(URLRejected, "a href")
	return "", false
}

// srcset filters the candidates of a srcset attribute, read by the algorithm
// of the HTML standard.
func (s *sanitizer) srcset(v string, sources *[]string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(v) && !s.stop; {
		for i < len(v) && (isHTMLSpace(rune(v[i])) || v[i] == ',') {
			i++
		}
		start := i
		for i < len(v) && !isHTMLSpace(rune(v[i])) {
			i++
		}
		if start == i {
			break
		}
		u := v[start:i]
		descriptor := ""
		if trimmed := strings.TrimRight(u, ","); trimmed != u {
			u = trimmed
		} else {
			from, depth := i, 0
			for ; i < len(v) && (v[i] != ',' || depth > 0); i++ {
				switch v[i] {
				case '(':
					depth++
				case ')':
					depth--
				}
			}
			descriptor = strings.TrimFunc(v[from:i], isHTMLSpace)
		}
		if descriptor != "" {
			number := descriptor[:len(descriptor)-1]
			if last := descriptor[len(descriptor)-1]; last != 'w' && last != 'x' || !onlyBytes(number, ".", 16) {
				continue
			}
		}
		out, ok := s.load(u, KindImage, "srcset")
		if r, form := classify(u); form == urlRemote {
			*sources = append(*sources, r)
		}
		if !ok || b.Len() > s.o.limits.MaxOutput {
			continue
		}
		// White space and an outer comma would split the candidate.
		out = strings.ReplaceAll(out, " ", "%20")
		if strings.HasPrefix(out, ",") {
			out = "%2C" + out[1:]
		}
		if strings.HasSuffix(out, ",") {
			out = out[:len(out)-1] + "%2C"
		}
		if b.Len() > 0 {
			b.WriteString(", ")
		}
		b.WriteString(out)
		if descriptor != "" {
			b.WriteString(" " + descriptor)
		}
	}
	return b.String(), b.Len() > 0
}

// percentDecode decodes the %XX of a "cid:" URL (RFC 2392 section 2).
func percentDecode(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	hex := func(c byte) int {
		switch {
		case c >= '0' && c <= '9':
			return int(c - '0')
		case c|0x20 >= 'a' && c|0x20 <= 'f':
			return int(c|0x20-'a') + 10
		}
		return -1
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && hex(s[i+1]) >= 0 && hex(s[i+2]) >= 0 {
			b = append(b, byte(hex(s[i+1])<<4|hex(s[i+2])))
			i += 2
			continue
		}
		b = append(b, s[i])
	}
	return strings.ToValidUTF8(string(b), "\uFFFD")
}
