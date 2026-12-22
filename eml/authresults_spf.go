package eml

import (
	"strings"

	"recursiveai.org/go/onemail/item"
)

// SPFResult is the result word of a Received-SPF field (RFC 7208 section 2.6).
type SPFResult string

// The results. SPFUnknown is any other word, kept in ReceivedSPF.ResultText.
const (
	SPFPass      SPFResult = "pass"
	SPFFail      SPFResult = "fail"
	SPFSoftFail  SPFResult = "softfail"
	SPFNeutral   SPFResult = "neutral"
	SPFNone      SPFResult = "none"
	SPFTempError SPFResult = "temperror"
	SPFPermError SPFResult = "permerror"
	SPFUnknown   SPFResult = "unknown"
)

// SPFPair is one key=value of a Received-SPF field, the key as written.
type SPFPair struct{ Key, Value string }

// ReceivedSPF is one Received-SPF field (RFC 7208 section 9.1). It records what
// some server said; nothing is checked.
type ReceivedSPF struct {
	Result SPFResult
	// ResultText is the result word in lower case.
	ResultText string
	// Comment is the comment after the result, without parentheses.
	Comment string
	// Pairs are every well formed key=value, in order.
	Pairs []SPFPair
	// Defects is what was skipped in parsing.
	Defects []item.Defect
}

// Get returns the value of the first pair with the key, compared ignoring ASCII
// case, or "".
func (r ReceivedSPF) Get(key string) string {
	for _, p := range r.Pairs {
		if authFold(p.Key, key) {
			return p.Value
		}
	}
	return ""
}

// ClientIP returns "client-ip" as written when it is an IPv4 or IPv6 address,
// else "".
func (r ReceivedSPF) ClientIP() string {
	if s := r.Get("client-ip"); isIPAddress(s) {
		return s
	}
	return ""
}

// ReceivedSPF parses every Received-SPF field of the header block, in order.
func (h *Header) ReceivedSPF() []ReceivedSPF {
	var out []ReceivedSPF
	for f := range h.All() {
		if authFold(f.Name(), "Received-SPF") {
			r := ParseReceivedSPF(f.Raw())
			authShift(r.Defects, f)
			out = append(out, r)
		}
	}
	return out
}

// ParseReceivedSPF reads the value of a Received-SPF field, folded or not. It
// never fails: an unknown result, text that is not a key=value pair and an
// unreadable client-ip are defects. At most 1,000 pairs are kept.
func ParseReceivedSPF(value []byte) ReceivedSPF {
	var r ReceivedSPF
	defect := func(at int) {
		if len(r.Defects) < 100 {
			r.Defects = append(r.Defects, item.Defect{Family: Family, Code: DefectInvalidReceivedSPF, Offset: int64(at)})
		}
	}
	lex := authLex(value)
	p := authCursor{t: lex.tokens}
	if t, ok := p.peek(); ok && t.kind == 'w' {
		r.ResultText = authLower(t.text)
		p.i++
	}
	r.Result = SPFUnknown
	for _, k := range [...]SPFResult{SPFPass, SPFFail, SPFSoftFail, SPFNeutral, SPFNone, SPFTempError, SPFPermError} {
		if r.ResultText == string(k) {
			r.Result = k
		}
	}
	if r.Result == SPFUnknown {
		defect(0)
	}
	p.comment = ""
	p.peek()
	r.Comment = p.comment
	rest := authLexer{tokens: lex.tokens[p.i:]}
	for _, c := range rest.clauses() {
		if len(r.Pairs) >= authMaxEntries {
			break
		}
		q := authCursor{t: c.tokens}
		t, more := q.peek()
		if !more {
			continue
		}
		key, _, ok := q.key()
		if ok {
			var v string
			if v, ok = q.value(); ok {
				_, extra := q.peek()
				ok = !extra
				r.Pairs = append(r.Pairs, SPFPair{key, v})
				if authFold(key, "client-ip") && !isIPAddress(v) {
					defect(t.at)
				}
			}
		}
		if !ok {
			defect(t.at)
		}
	}
	return r
}

// Format writes the field's value on one line, ready for [Header.Add] under the
// name "Received-SPF". ResultText is written when set, else Result. It refuses,
// with [ErrInvalidAuthenticationValue], what [AuthenticationResults.Format]
// refuses.
func (r ReceivedSPF) Format() (string, error) {
	w := authWriter{}
	if r.ResultText != "" {
		w.keyword(r.ResultText)
	} else {
		w.keyword(string(r.Result))
	}
	w.comment(r.Comment)
	for i, p := range r.Pairs {
		if i > 0 {
			w.raw(";")
		}
		w.raw(" ")
		w.keyword(p.Key)
		w.raw("=")
		w.value(p.Value, true)
	}
	return w.done()
}

// isIPAddress accepts dotted IPv4 and the text forms of IPv6 (RFC 4291 section
// 2.2), with an optional zone.
func isIPAddress(s string) bool {
	if !strings.Contains(s, ":") {
		return isIPv4(s)
	}
	s, zone, zoned := strings.Cut(s, "%")
	if zoned && zone == "" || len(s) > 45 {
		return false
	}
	groups := 8
	if i := strings.LastIndexByte(s, ':'); strings.Contains(s[i+1:], ".") {
		if !isIPv4(s[i+1:]) {
			return false
		}
		groups = 6
		// Keep a "::" that ends just before the IPv4 part.
		if i > 0 && s[i-1] == ':' {
			s = s[:i+1]
		} else {
			s = s[:i]
		}
	}
	head, tail, gap := strings.Cut(s, "::")
	n := 0
	for _, part := range []string{head, tail} {
		if part == "" {
			continue
		}
		for _, g := range strings.Split(part, ":") {
			if g == "" || len(g) > 4 || strings.Trim(g, "0123456789abcdefABCDEF") != "" {
				return false
			}
			n++
		}
	}
	if gap {
		return n < groups
	}
	return n == groups
}

func isIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		n, ok := authNumber(p)
		if !ok || n > 255 || len(p) > 1 && p[0] == '0' {
			return false
		}
	}
	return true
}
