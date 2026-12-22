package rtf

import "strings"

// linkTarget reads the address of a HYPERLINK field instruction. url is ""
// for other fields. safe is false for an address that must not become a link.
func linkTarget(instruction string) (url string, safe bool) {
	rest := strings.TrimSpace(instruction)
	if len(rest) < 9 || !strings.EqualFold(rest[:9], "HYPERLINK") {
		return "", false
	}
	rest = rest[9:]
	target, anchor := "", ""
	for {
		var arg string
		quoted := strings.HasPrefix(strings.TrimLeft(rest, " \t"), `"`)
		arg, rest = fieldArgument(rest)
		if arg == "" && rest == "" {
			break
		}
		switch arg {
		case `\l`:
			anchor, rest = fieldArgument(rest)
		case `\o`, `\t`:
			_, rest = fieldArgument(rest)
		default:
			if target == "" && (quoted || !strings.HasPrefix(arg, `\`)) {
				target = arg
			}
		}
	}
	// A browser ignores control characters inside an address, so they are
	// removed before the scheme is judged.
	target = strings.TrimSpace(printable(strings.ReplaceAll(target, "\t", "")))
	if anchor = printable(anchor); anchor != "" {
		target += "#" + anchor
	}
	if target == "" {
		return "", false
	}
	return target, safeLink(target)
}

// safeLink allows the schemes that open a page or start a message or call, and
// anchors within the document. Everything else is refused, relative addresses
// included.
func safeLink(url string) bool {
	if url[0] == '#' {
		return true
	}
	for _, scheme := range []string{"http:", "https:", "mailto:", "ftp:", "ftps:", "tel:", "sms:", "news:", "nntp:", "sip:", "xmpp:"} {
		if len(url) > len(scheme) && strings.EqualFold(url[:len(scheme)], scheme) {
			return true
		}
	}
	return false
}

// fieldArgument takes the next argument of a field instruction: a quoted
// string, in which a backslash escapes the next character, or a word.
func fieldArgument(s string) (arg, rest string) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", ""
	}
	if s[0] != '"' {
		i := strings.IndexAny(s, " \t\"")
		if i < 0 {
			return s, ""
		}
		return s[:i], s[i:]
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), s[i+1:]
		case '\\':
			if i+1 < len(s) {
				i++
			}
		}
		b.WriteByte(s[i])
	}
	return b.String(), ""
}
