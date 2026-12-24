package compose

import (
	"strings"
	"unicode"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// recipients collects To and Cc, each address once, up to the limit.
type recipients struct {
	c             *composer
	seen, own     map[string]bool
	to, cc        []item.Address
	unaddressable []item.Address
	// consulted is set when the original's recipients are asked for, so that
	// their not being whole matters.
	consulted bool
}

func (c *composer) newRecipients() *recipients {
	r := &recipients{c: c, seen: map[string]bool{}, own: map[string]bool{}}
	for _, a := range c.own {
		r.own[strings.ToLower(a)] = true
	}
	return r
}

// add puts the usable addresses of list on dst.
func (r *recipients) add(dst *[]item.Address, list []item.Address, skipOwn bool) {
	for _, a := range list {
		key := strings.ToLower(a.Addr)
		if skipOwn && r.own[key] {
			continue
		}
		a.Name = strings.TrimSpace(oneLine(a.Name))
		if a.X500 != "" && !strings.Contains(a.Addr, "@") {
			x := "x500:" + strings.ToLower(a.X500)
			if !r.seen[x] && len(r.unaddressable) < r.c.limits.MaxRecipients {
				r.seen[x] = true
				r.unaddressable = append(r.unaddressable, a)
				r.c.defect(DefectUnaddressableRecipient)
			}
			continue
		}
		if !usableAddress(a.Addr) || !r.c.writableAddress(eml.Address{Name: a.Name, Addr: a.Addr}) {
			r.c.defect(DefectInvalidAddressDropped)
			continue
		}
		if r.seen[key] {
			continue
		}
		if len(r.to)+len(r.cc) >= r.c.limits.MaxRecipients {
			r.c.defect(DefectTooManyRecipients)
			return
		}
		r.seen[key] = true
		*dst = append(*dst, a)
	}
}

// usableAddress accepts one address that can be written and sent to: a local
// part, "@" and a domain (RFC 5322 section 3.4.1).
func usableAddress(s string) bool {
	if len(s) > 320 {
		return false
	}
	quoted, literal := false, false
	at := -1
	for i, r := range s {
		switch {
		case unicode.IsControl(r):
			return false
		case quoted:
			// A backslash pair: the escaped quote does not close.
			if r == '"' && !escaped(s, i) {
				quoted = false
			}
		case literal:
			literal = r != ']'
		case r == '"' && at < 0:
			quoted = true
		case r == '[' && at >= 0:
			literal = true
		case r == '@':
			if at >= 0 {
				return false
			}
			at = i
		case unicode.IsSpace(r) || strings.ContainsRune(`()<>[]:;,\"`, r):
			return false
		}
	}
	return !quoted && !literal && at > 0 && at < len(s)-1
}

// escaped reports an odd run of backslashes before s[i].
func escaped(s string, i int) bool {
	n := 0
	for i--; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

// headerAddresses reads an address field a MIME message may have beyond those
// the shared view shows.
func headerAddresses(orig item.Item, name string) ([]item.Address, bool) {
	m, ok := orig.(*eml.Message)
	if !ok || m.Root == nil {
		return nil, false
	}
	f, ok := m.Root.Header.Lookup(name)
	if !ok {
		return nil, false
	}
	var list []item.Address
	for _, a := range f.Addresses() {
		if a.Group {
			list = append(list, a.Members...)
		} else {
			list = append(list, item.Address{Name: a.Name, Addr: a.Addr})
		}
	}
	return list, len(list) > 0
}

// reply fills the recipients of a reply or reply-all.
func (r *recipients) reply(orig item.Item, all bool) {
	target, ok := headerAddresses(orig, "Mail-Reply-To")
	if !ok {
		if target = orig.ReplyTo(); len(target) == 0 {
			target = orig.From()
		}
	}
	// A reply to the user's own message goes to whom that message went.
	own := len(target) > 0
	for _, a := range target {
		own = own && r.own[strings.ToLower(a.Addr)]
	}
	r.consulted = all
	if own {
		r.consulted = true
		target = orig.To()
	}
	if !all {
		r.add(&r.to, target, false)
	} else if followup, ok := headerAddresses(orig, "Mail-Followup-To"); ok {
		r.add(&r.to, followup, true)
	} else {
		r.add(&r.to, target, true)
		r.add(&r.to, orig.To(), true)
		r.add(&r.cc, orig.Cc(), true)
	}
	if len(r.to) == 0 {
		r.to, r.cc = r.cc, nil
	}
	if len(r.to) == 0 {
		r.consulted = true
		r.add(&r.to, orig.To(), false)
	}
	if len(r.to) == 0 {
		r.c.defect(DefectNoReplyTarget)
	}
}
