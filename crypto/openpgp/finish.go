package openpgp

import (
	"fmt"
	"slices"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/crypto/internal/show"
	"recursiveai.org/go/onemail/eml"
)

// identify fills in what is known of each signer apart from the sender.
func (o *opener) identify(l *Layer) {
	// The limit is on the signatures of all layers together.
	if len(l.Signers) > o.signers {
		l.Signers = l.Signers[:max(o.signers, 0)]
		l.fail(StatusLimitExceeded, fmt.Errorf("openpgp: more signatures than the limit: %w", onecrypto.ErrLimit))
	}
	o.signers -= len(l.Signers)
	for _, s := range l.Signers {
		sig := s.Signature
		s.Certificate = sig.Signer
		switch {
		case sig.Key != nil:
			s.KeyFingerprint = sig.Key.Fingerprint()
		case sig.Packet != nil:
			if f, _ := sig.Packet.Issuers(); len(f) > 0 {
				s.KeyFingerprint = f[0]
			}
		}
		if len(sig.Warnings) > 0 {
			l.add(DefectWeakAlgorithms)
		}
		if sig.Packet != nil {
			switch HashName(sig.Packet.Hash) {
			case "md5", "sha1", "ripemd160":
				l.add(DefectWeakAlgorithms)
			}
		}
		// The user IDs of a certificate that could not be judged are not
		// looked at: each would take as long again.
		if c := s.Certificate; c != nil && !s.Unchecked() {
			var unjudged []string
			for _, u := range c.UserIDs {
				if u.Attribute != nil {
					continue
				}
				// A user ID the key did not sign can be added to a public
				// certificate by anyone.
				if state := c.UserIDState(u, sig.Created, o.verify); state.Signature == nil {
					if state.LimitReached {
						unjudged = append(unjudged, u.Email())
					}
					continue
				}
				s.UserIDs = append(s.UserIDs, u.ID)
				if a := u.Email(); a != "" {
					s.addresses = append(s.addresses, a)
				}
			}
			// The sender's user ID left unjudged is a limit reached, not a
			// certificate that does not name the sender.
			if l.OK() && o.unjudgedSender(unjudged, s.addresses) {
				l.fail(StatusLimitExceeded, fmt.Errorf("openpgp: the sender's user ID was not judged: %w", onecrypto.ErrLimit))
			}
		}
		o.res.Signers = append(o.res.Signers, s)
	}
}

// unjudgedSender reports an author of the message among unjudged that no
// judged address names.
func (o *opener) unjudgedSender(unjudged, judged []string) bool {
	if len(unjudged) == 0 || o.outer == nil {
		return false
	}
	var outer sender.Authors
	outer.Add(o.outer)
	return outer.Present() && !outer.CoveredBy(judged) && outer.CoveredBy(append(unjudged, judged...))
}

// claim notes the authors that the content of a layer names, in its own header
// and in that of a message it wraps: a mail program may show either.
func (o *opener) claim(content *eml.Message) {
	entities := []*eml.Entity{content.Root}
	if in := show.HeaderEntity(content); in != content.Root {
		entities = append(entities, in)
	}
	for _, e := range entities {
		o.claimed.Add(e)
	}
}

func addresses(f eml.Field) []string {
	var list []string
	for _, a := range f.Addresses() {
		if !a.Group {
			list = append(list, a.Addr)
			continue
		}
		for _, m := range a.Members {
			list = append(list, m.Addr)
		}
	}
	return list
}

// sender compares a signer with the authors of the message and with those
// that protected content names itself: every one has to be among the
// certificate's addresses. named holds, folded, the addresses of the outer
// From, to choose the user ID to report.
func (o *opener) sender(s *SignerResult, outer *sender.Authors, named map[string]bool) {
	switch {
	case s.Certificate == nil:
		s.SenderMatch = NoCertificate
	case !outer.Present() && !o.claimed.Present():
		s.SenderMatch = NoSenderAddress
	case len(s.addresses) == 0:
		s.SenderMatch = NoCertificateAddress
	case outer.Present() && !outer.CoveredBy(s.addresses), o.claimed.Present() && !o.claimed.CoveredBy(s.addresses):
		s.SenderMatch = SenderMismatch
	default:
		s.SenderMatch = SenderMatches
		for _, id := range s.UserIDs {
			if named[sender.Fold(emailOf(s.Certificate, id))] {
				s.UserID = id
				break
			}
		}
	}
}

func emailOf(c *pgp.Certificate, id string) string {
	if c == nil || id == "" {
		return ""
	}
	for _, u := range c.UserIDs {
		if u.ID == id {
			return u.Email()
		}
	}
	return ""
}

// finish judges the sender, places the content and builds what is shown.
func (o *opener) finish(content *eml.Message, bad bool) {
	r := o.res
	r.markOverEncrypted()
	var outer sender.Authors
	outer.Add(o.outer)
	named := map[string]bool{}
	for f := range o.outer.Header.All() {
		if n := lower(f.Name()); (n == "from" || n == "sender") && len(r.Signers) > 0 {
			for _, a := range addresses(f) {
				if a != "" {
					named[sender.Fold(a)] = true
				}
			}
		}
	}
	for _, s := range r.Signers {
		o.sender(s, &outer, named)
	}
	if len(r.Layers) == 0 {
		return
	}
	if bad {
		r.Unverified = content
	} else {
		r.Content = content
	}
	var protected *eml.Entity
	if content != nil && r.Authenticated() && show.Marked(content) {
		protected = show.HeaderEntity(content)
		// HP-Outer records what was written outside (RFC 9788 section 2.2);
		// it is not a field of the message.
		r.Outside.ProtectedHeaders = slices.DeleteFunc(headerNames(protected), func(n string) bool { return n == "hp-outer" })
	}
	var replaced []string
	if len(r.Outside.ProtectedHeaders) > 0 {
		r.Defects = append(r.Defects, defect(DefectProtectedHeaders))
		o.recipients(protected)
		replaced = o.replace(protected)
	} else {
		r.Defects = append(r.Defects, defect(DefectHeadersNotProtected))
	}
	if content != nil {
		r.shown = show.Message(o.outer, content, o.shownFrom, protected, replaced, r.Outside.Dropped)
	}
	if r.shown == nil {
		r.shown = show.HeadersOnly(o.outer)
	}
}

// replace returns the fields to show from the protected entity, and notes the
// outer ones to leave out.
func (o *opener) replace(protected *eml.Entity) []string {
	r := o.res
	replaced := r.Outside.ProtectedHeaders
	// The protected fields may be many: they are looked up in a set.
	set := make(map[string]bool, len(replaced))
	for _, n := range replaced {
		set[n] = true
	}
	for f := range o.outer.Header.All() {
		n := lower(f.Name())
		if slices.Contains(show.Displayed, n) && !set[n] && !slices.Contains(r.Outside.Dropped, n) {
			r.Outside.Dropped = append(r.Outside.Dropped, n)
		}
	}
	if len(r.Outside.Dropped) > 0 {
		r.Defects = append(r.Defects, defect(DefectOuterHeadersDropped))
	}
	// A signed From that no signer's key names is only a claim, so the sender
	// stays as the message gives it (RFC 9788 sections 4.4.3 and 10.1).
	bound := func(s *SignerResult) bool { return s.Valid() && o.claimed.CoveredBy(s.addresses) }
	if !o.claimed.Present() || slices.ContainsFunc(r.covering(), bound) {
		return replaced
	}
	r.Defects = append(r.Defects, defect(DefectProtectedSenderMismatch))
	r.claimedAddress = firstSender(&protected.Header)
	r.outerAddress = firstSender(&o.outer.Header)
	return slices.DeleteFunc(slices.Clone(replaced), func(n string) bool { return n == "from" || n == "sender" })
}

// firstSender is the first address of From, or else of Sender.
func firstSender(h *eml.Header) string {
	for _, name := range []string{"From", "Sender"} {
		if f, ok := h.Lookup(name); ok {
			if a := addresses(f); len(a) > 0 {
				return a[0]
			}
		}
	}
	return ""
}

// recipients compares the protected recipients with the reader, which shows a
// message that was signed for one person and encrypted again to another.
func (o *opener) recipients(protected *eml.Entity) {
	if !o.res.Encrypted() {
		return
	}
	reader := o.cfg.recipients
	if len(reader) == 0 {
		for _, c := range o.cfg.secrets {
			for _, u := range c.UserIDs {
				if a := u.Email(); a != "" && c.UserIDState(u, o.cfg.at, o.verify).Signature != nil {
					reader = append(reader, a)
				}
			}
		}
	}
	if len(reader) == 0 {
		return
	}
	var named []string
	found := false
	for f := range protected.Header.All() {
		if n := lower(f.Name()); n == "to" || n == "cc" {
			found = true
			named = append(named, addresses(f)...)
		}
	}
	if !found {
		o.res.Defects = append(o.res.Defects, defect(DefectRecipientsMissing))
		return
	}
	set := make(map[string]bool, len(named))
	for _, n := range named {
		set[lower(n)] = true
	}
	if slices.ContainsFunc(reader, func(a string) bool { return set[lower(a)] }) {
		return
	}
	o.res.Defects = append(o.res.Defects, defect(DefectRecipientMismatch))
}
