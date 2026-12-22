package krb5

import (
	"fmt"
	"slices"
	"strings"
)

// Name types (RFC 4120 section 6.2). They are hints and do not change which
// principal is meant.
const (
	NameTypePrincipal = 1
	NameTypeService   = 2
	NameTypeHost      = 3
)

// Principal is a Kerberos name, such as alice@EXAMPLE.COM or
// smtp/mail.example.com@EXAMPLE.COM.
type Principal struct {
	Realm      string
	NameType   int32
	Components []string
}

// ParsePrincipal reads the usual text form: components separated by "/", then
// "@" and the realm, which may be left out. A backslash quotes the next
// character.
func ParsePrincipal(s string) (Principal, error) {
	p := Principal{NameType: NameTypePrincipal}
	var part strings.Builder
	inRealm := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			if i++; i == len(s) {
				return Principal{}, fmt.Errorf("%w: principal ends in a backslash", ErrFormat)
			}
			part.WriteByte(s[i])
		case c == '/' && !inRealm:
			p.Components = append(p.Components, part.String())
			part.Reset()
		case c == '@':
			if inRealm {
				return Principal{}, fmt.Errorf("%w: principal holds two realms", ErrFormat)
			}
			inRealm = true
			p.Components = append(p.Components, part.String())
			part.Reset()
		default:
			part.WriteByte(c)
		}
	}
	if inRealm {
		p.Realm = part.String()
	} else {
		p.Components = append(p.Components, part.String())
	}
	if slices.Contains(p.Components, "") || inRealm && p.Realm == "" {
		return Principal{}, fmt.Errorf("%w: principal with an empty part", ErrFormat)
	}
	return p, nil
}

// String returns the text form, which ParsePrincipal reads back.
func (p Principal) String() string {
	quote := strings.NewReplacer(`\`, `\\`, `/`, `\/`, `@`, `\@`)
	parts := make([]string, len(p.Components))
	for i, c := range p.Components {
		parts[i] = quote.Replace(c)
	}
	s := strings.Join(parts, "/")
	if p.Realm != "" {
		s += "@" + quote.Replace(p.Realm)
	}
	return s
}

// same compares names and realms exactly, ignoring the name type.
func (p Principal) same(q Principal) bool {
	return p.Realm == q.Realm && slices.Equal(p.Components, q.Components)
}

// salt is the default salt of RFC 4120 section 4.
func (p Principal) salt() string { return p.Realm + strings.Join(p.Components, "") }

func (p Principal) isTGS() bool { return len(p.Components) == 2 && p.Components[0] == "krbtgt" }

func tgsName(of, in string) Principal {
	return Principal{Realm: in, NameType: NameTypeService, Components: []string{"krbtgt", of}}
}
