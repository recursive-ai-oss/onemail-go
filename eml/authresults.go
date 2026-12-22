package eml

import (
	"errors"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// Defects of the authentication header fields. They are reported by
// [ParseAuthenticationResults] and [ParseReceivedSPF].
const (
	DefectAuthenticationResultsMissingID         item.Code = "authentication-results-missing-id"
	DefectAuthenticationResultsInvalidVersion    item.Code = "authentication-results-invalid-version"
	DefectInvalidAuthenticationResults           item.Code = "invalid-authentication-results"
	DefectAmbiguousAuthenticationResultsNone     item.Code = "ambiguous-authentication-results-none"
	DefectAmbiguousAuthenticationResultsProperty item.Code = "ambiguous-authentication-results-property"
	DefectInvalidReceivedSPF                     item.Code = "invalid-received-spf"
)

// ErrInvalidAuthenticationValue is returned when an authentication field cannot
// be written without changing its meaning: a method or property name that is not
// a keyword, or a value holding a line break or another control character.
var ErrInvalidAuthenticationValue = errors.New("eml: value cannot be written in an authentication field")

// authMaxEntries bounds the method results and properties kept from one field.
const authMaxEntries = 1000

// AuthenticationResults is one Authentication-Results field (RFC 8601).
//
// Parsing reports what a field says and nothing more: anyone can write such a
// field, so a caller must check that AuthServID names a server it trusts and
// that the field was added inside its own boundary (RFC 8601 section 5).
type AuthenticationResults struct {
	// AuthServID names the server that made the checks, or "" when the field
	// does not say.
	AuthServID string
	// Version is the field's version, or 0 when none is written.
	Version int
	// None reports the "none" form: no authentication was done.
	None bool
	// Results are the method results in the order written.
	Results []AuthResult
	// Defects is what was repaired or skipped in parsing.
	Defects []item.Defect
}

// AuthResult is the result of one authentication method.
type AuthResult struct {
	// Method is the method name in lower case, such as "dkim".
	Method string
	// MethodVersion is the method's version, or 0 when none is written.
	MethodVersion int
	// Result is the result keyword in lower case, such as "pass".
	Result string
	// Comment is the comment written after the result, without parentheses.
	Comment string
	// Reason is the value of "reason=".
	Reason string
	// Properties are the ptype.property=value items in order.
	Properties []AuthProperty
}

// AuthProperty is one ptype.property=value item of a method result.
type AuthProperty struct {
	// Type is the ptype, such as "header" or "smtp"; "" when none is written.
	Type string
	// Name is the property, such as "d" or "mailfrom".
	Name string
	// Value is the value without quoting.
	Value string
	// Comment is the comment written after the value.
	Comment string
}

// Property returns the first property with the given type and name, compared
// ignoring ASCII case.
func (r AuthResult) Property(ptype, name string) (AuthProperty, bool) {
	for _, p := range r.Properties {
		if authFold(p.Type, ptype) && authFold(p.Name, name) {
			return p, true
		}
	}
	return AuthProperty{}, false
}

// AuthResultKind classifies a result keyword (RFC 8601 section 2.7).
type AuthResultKind string

// The result kinds. AuthOther is any keyword not listed.
const (
	AuthPass      AuthResultKind = "pass"
	AuthFail      AuthResultKind = "fail"
	AuthSoftFail  AuthResultKind = "softfail"
	AuthNeutral   AuthResultKind = "neutral"
	AuthNone      AuthResultKind = "none"
	AuthPolicy    AuthResultKind = "policy"
	AuthTempError AuthResultKind = "temperror"
	AuthPermError AuthResultKind = "permerror"
	AuthOther     AuthResultKind = "other"
)

// Kind classifies Result.
func (r AuthResult) Kind() AuthResultKind {
	for _, k := range [...]AuthResultKind{AuthPass, AuthFail, AuthSoftFail, AuthNeutral, AuthNone, AuthPolicy, AuthTempError, AuthPermError} {
		if authFold(r.Result, string(k)) {
			return k
		}
	}
	return AuthOther
}

// AuthenticationResults parses every Authentication-Results field of the header
// block, in order. Defect offsets are positions in the message when the field
// was read from one.
func (h *Header) AuthenticationResults() []AuthenticationResults {
	var out []AuthenticationResults
	for f := range h.All() {
		if authFold(f.Name(), "Authentication-Results") {
			a := ParseAuthenticationResults(f.Raw())
			authShift(a.Defects, f)
			out = append(out, a)
		}
	}
	return out
}

func authShift(d []item.Defect, f Field) {
	base := int64(f.colon + 1)
	if f.start > 0 {
		base += f.start
	}
	for i := range d {
		d[i].Offset += base
	}
}

// ParseAuthenticationResults reads the value of an Authentication-Results field,
// folded or not. It never fails: clauses that can be read are kept and each
// repair is a defect. A first word followed by "=" is taken as a result, not as
// the server's name. At most 1,000 results and properties are kept.
func ParseAuthenticationResults(value []byte) AuthenticationResults {
	var a AuthenticationResults
	lex := authLex(value)
	defect := func(code item.Code, at int) {
		if len(a.Defects) < 100 {
			a.Defects = append(a.Defects, item.Defect{Family: Family, Code: code, Offset: int64(at)})
		}
	}
	clauses := lex.clauses()
	if lex.openQuote >= 0 {
		defect(DefectUnterminatedQuote, lex.openQuote)
	}
	if lex.openComment >= 0 {
		defect(DefectInvalidAuthenticationResults, lex.openComment)
	}
	head := clauses[0]
	words := head.words()
	switch {
	case len(words) == 0:
		defect(DefectAuthenticationResultsMissingID, 0)
		clauses = clauses[1:]
	case head.hasEquals():
		defect(DefectAuthenticationResultsMissingID, words[0].at)
	default:
		a.AuthServID = words[0].text
		if len(words) > 1 {
			v, ok := authNumber(words[1].text)
			if ok && len(words) == 2 {
				a.Version = v
			} else {
				defect(DefectAuthenticationResultsInvalidVersion, words[1].at)
			}
		}
		clauses = clauses[1:]
	}
	kept, noneAt := 0, -1
	for i, c := range clauses {
		w := c.words()
		if len(w) == 0 {
			// A semicolon at the very end is common and harmless.
			if i != len(clauses)-1 {
				defect(DefectInvalidAuthenticationResults, c.at)
			}
			continue
		}
		if len(w) == 1 && !w[0].quoted && authFold(w[0].text, "none") && !c.hasEquals() {
			noneAt = w[0].at
			continue
		}
		if kept >= authMaxEntries {
			break
		}
		r, ok := c.method(&kept, defect)
		if !ok {
			defect(DefectInvalidAuthenticationResults, w[0].at)
			continue
		}
		a.Results = append(a.Results, r)
	}
	if noneAt >= 0 {
		if len(a.Results) == 0 {
			a.None = true
		} else {
			defect(DefectAmbiguousAuthenticationResultsNone, noneAt)
		}
	}
	return a
}

// authToken is a word, a quoted string, "=" or a comment.
type authToken struct {
	kind   byte // 'w', '"', '=', '(', ';'
	text   string
	at     int
	spaced bool // white space or a comment comes before
}

type authLexer struct {
	tokens                 []authToken
	openQuote, openComment int
}

func authLex(b []byte) *authLexer {
	l := &authLexer{openQuote: -1, openComment: -1}
	spaced := true
	add := func(t authToken) {
		t.spaced, spaced = spaced, false
		l.tokens = append(l.tokens, t)
	}
	for i := 0; i < len(b); {
		switch c := b[i]; c {
		case ' ', '\t', '\r', '\n':
			spaced = true
			i++
		case ';', '=':
			add(authToken{kind: c, at: i})
			i++
		case '"':
			var s []byte
			j, closed := i+1, false
			for ; j < len(b); j++ {
				if b[j] == '\\' && j+1 < len(b) {
					j++
				} else if b[j] == '"' {
					closed = true
					j++
					break
				} else if b[j] == '\r' || b[j] == '\n' {
					continue
				}
				s = append(s, b[j])
			}
			if !closed {
				l.openQuote = i
			}
			add(authToken{kind: '"', text: authText(s), at: i})
			i = j
		case '(':
			var s []byte
			j, depth := i+1, 1
			for ; j < len(b); j++ {
				switch b[j] {
				case '\\':
					if j+1 < len(b) {
						j++
					}
				case '(':
					depth++
				case ')':
					depth--
				case '\r', '\n':
					continue
				}
				if depth == 0 {
					j++
					break
				}
				s = append(s, b[j])
			}
			if depth != 0 {
				l.openComment = i
			}
			add(authToken{kind: '(', text: authText(s), at: i})
			spaced = true
			i = j
		default:
			j := i + 1
			for j < len(b) && strings.IndexByte(" \t\r\n;=\"(", b[j]) < 0 {
				j++
			}
			add(authToken{kind: 'w', text: authText(b[i:j]), at: i})
			i = j
		}
	}
	return l
}

func authText(b []byte) string { return strings.ToValidUTF8(string(b), "\uFFFD") }

// authClause is the tokens between two semicolons.
type authClause struct {
	tokens []authToken
	at     int
}

func (l *authLexer) clauses() []authClause {
	var out []authClause
	start, at := 0, 0
	for i, t := range l.tokens {
		if t.kind == ';' {
			out = append(out, authClause{l.tokens[start:i], at})
			start, at = i+1, t.at
		}
	}
	return append(out, authClause{l.tokens[start:], at})
}

func (c authClause) words() []struct {
	text   string
	at     int
	quoted bool
} {
	var out []struct {
		text   string
		at     int
		quoted bool
	}
	for _, t := range c.tokens {
		if t.kind == 'w' || t.kind == '"' {
			out = append(out, struct {
				text   string
				at     int
				quoted bool
			}{t.text, t.at, t.kind == '"'})
			if len(out) == 3 {
				break
			}
		}
	}
	return out
}

func (c authClause) hasEquals() bool {
	for _, t := range c.tokens {
		if t.kind == '=' {
			return true
		}
	}
	return false
}

// authCursor walks the tokens of one clause, collecting comments it passes.
type authCursor struct {
	t       []authToken
	i       int
	comment string
}

func (p *authCursor) peek() (authToken, bool) {
	for p.i < len(p.t) && p.t[p.i].kind == '(' {
		if p.comment == "" {
			p.comment = strings.TrimSpace(p.t[p.i].text)
		}
		p.i++
	}
	if p.i < len(p.t) {
		return p.t[p.i], true
	}
	return authToken{}, false
}

// key reads words up to "=", joined: "policy . expired" is "policy.expired".
func (p *authCursor) key() (string, int, bool) {
	var b strings.Builder
	at, n := 0, 0
	for {
		t, ok := p.peek()
		if !ok || t.kind == '"' {
			return b.String(), at, false
		}
		p.i++
		if t.kind == '=' {
			return b.String(), at, n > 0
		}
		// Two words with no "." or "/" between them are not one name.
		if n > 0 && !strings.ContainsAny(t.text[:1], "./") {
			s := b.String()
			if c := s[len(s)-1]; c != '.' && c != '/' {
				p.i--
				return s, at, false
			}
		}
		if n == 0 {
			at = t.at
		}
		n++
		b.WriteString(t.text)
	}
}

// value reads the run of adjacent tokens that makes one value.
func (p *authCursor) value() (string, bool) {
	t, ok := p.peek()
	if !ok {
		return "", false
	}
	var b strings.Builder
	for {
		if t.kind == '=' {
			b.WriteByte('=')
		} else {
			b.WriteString(t.text)
		}
		p.i++
		if p.i >= len(p.t) || p.t[p.i].spaced || p.t[p.i].kind == '(' {
			return b.String(), true
		}
		t = p.t[p.i]
	}
}

func (c authClause) method(kept *int, defect func(item.Code, int)) (AuthResult, bool) {
	var r AuthResult
	p := authCursor{t: c.tokens}
	name, _, ok := p.key()
	if !ok {
		return r, false
	}
	name, version, versioned := strings.Cut(name, "/")
	if versioned {
		if r.MethodVersion, ok = authNumber(version); !ok {
			defect(DefectInvalidAuthenticationResults, c.tokens[0].at)
		}
	}
	result, ok := p.value()
	if !ok || name == "" {
		return r, false
	}
	r.Method, r.Result = authLower(name), authLower(result)
	*kept++
	p.peek()
	r.Comment = p.comment
	for *kept < authMaxEntries {
		p.comment = ""
		if _, more := p.peek(); !more {
			break
		}
		key, at, ok := p.key()
		if !ok {
			// Skip a token only when nothing was read, so that a stray word
			// does not take the property after it.
			if key == "" && p.i < len(p.t) {
				at = p.t[p.i].at
				p.i++
			}
			defect(DefectInvalidAuthenticationResults, at)
			continue
		}
		val, ok := p.value()
		if !ok {
			defect(DefectInvalidAuthenticationResults, at)
			break
		}
		p.comment = ""
		p.peek()
		if authFold(key, "reason") {
			r.Reason = val
			continue
		}
		prop := AuthProperty{Value: val, Comment: p.comment}
		if ptype, pname, dotted := strings.Cut(key, "."); dotted {
			prop.Type, prop.Name = ptype, pname
		} else {
			prop.Name = key
			defect(DefectAmbiguousAuthenticationResultsProperty, at)
		}
		r.Properties = append(r.Properties, prop)
		*kept++
	}
	return r, true
}

// Format writes the field's value on one line, ready for [Header.Add] under the
// name "Authentication-Results". Values are quoted where their characters need
// it. It returns [ErrInvalidAuthenticationValue] rather than write a name that
// is not a keyword or a value with a control character, so text from outside can
// never start a header field or add a result. Defects are not written.
func (a AuthenticationResults) Format() (string, error) {
	w := authWriter{}
	w.value(a.AuthServID, false)
	if a.AuthServID == "" {
		return "", ErrInvalidAuthenticationValue
	}
	if a.Version > 0 {
		w.raw(" " + strconv.Itoa(a.Version))
	}
	if len(a.Results) == 0 {
		w.raw("; none")
	}
	for _, r := range a.Results {
		w.raw("; ")
		w.keyword(r.Method)
		if r.MethodVersion > 0 {
			w.raw("/" + strconv.Itoa(r.MethodVersion))
		}
		w.raw("=")
		w.keyword(r.Result)
		w.comment(r.Comment)
		if r.Reason != "" {
			w.raw(" reason=")
			w.value(r.Reason, false)
		}
		for _, p := range r.Properties {
			w.raw(" ")
			if p.Type != "" {
				w.keyword(p.Type)
				w.raw(".")
			}
			w.keyword(p.Name)
			w.raw("=")
			w.value(p.Value, true)
			w.comment(p.Comment)
		}
	}
	return w.done()
}

type authWriter struct {
	b   strings.Builder
	bad bool
}

func (w *authWriter) raw(s string) { w.b.WriteString(s) }

func (w *authWriter) done() (string, error) {
	if w.bad {
		return "", ErrInvalidAuthenticationValue
	}
	return w.b.String(), nil
}

func (w *authWriter) check(s string) {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 && c != '\t' || c == 0x7F {
			w.bad = true
		}
	}
}

func (w *authWriter) keyword(s string) {
	if s == "" {
		w.bad = true
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' && i > 0) {
			w.bad = true
		}
	}
	w.raw(s)
}

// isAuthToken reports an RFC 2045 token, with UTF-8 allowed (RFC 8601 errata
// and RFC 6532).
func isAuthToken(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c == 0x7F || strings.IndexByte("()<>@,;:\\\"/[]?=", c) >= 0 {
			return false
		}
	}
	return s != ""
}

// value writes a token or a quoted string. An address form may stay bare where
// the grammar has pvalue.
func (w *authWriter) value(s string, address bool) {
	w.check(s)
	if isAuthToken(s) {
		w.raw(s)
		return
	}
	if local, domain, ok := strings.Cut(s, "@"); address && ok && (local == "" || isAuthToken(local)) && isAuthToken(domain) {
		w.raw(s)
		return
	}
	w.raw(`"`)
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' {
			w.b.WriteByte('\\')
		}
		w.b.WriteByte(s[i])
	}
	w.raw(`"`)
}

func (w *authWriter) comment(s string) {
	if s == "" {
		return
	}
	w.check(s)
	w.raw(" (")
	for i := 0; i < len(s); i++ {
		if s[i] == '(' || s[i] == ')' || s[i] == '\\' {
			w.b.WriteByte('\\')
		}
		w.b.WriteByte(s[i])
	}
	w.raw(")")
}

func authNumber(s string) (int, bool) {
	if s == "" || len(s) > 9 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, true
}

func authLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func authFold(a, b string) bool { return len(a) == len(b) && authLower(a) == authLower(b) }
