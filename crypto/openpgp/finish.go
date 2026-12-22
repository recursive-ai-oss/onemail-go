package openpgp

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/eml"
)

// identify fills in what is known of each signer apart from the sender.
func (o *opener) identify(l *Layer) {
	// The limit is on the signatures of all layers together.
	if len(l.Signers) > o.signers {
		l.Signers = l.Signers[:max(o.signers, 0)]
		l.fail(StatusLimitExceeded, errors.New("openpgp: more signatures than the limit"))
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
		if c := s.Certificate; c != nil {
			for _, u := range c.UserIDs {
				// A user ID the key did not sign can be added to a public
				// certificate by anyone.
				if u.Attribute != nil || c.UserIDState(u, sig.Created, o.verify).Signature == nil {
					continue
				}
				s.UserIDs = append(s.UserIDs, u.ID)
				if a := u.Email(); a != "" {
					s.addresses = append(s.addresses, a)
				}
			}
		}
		o.res.Signers = append(o.res.Signers, s)
	}
}

// claim notes the authors that the content of a layer names, in its own header
// and in that of a message it wraps: a mail program may show either.
func (o *opener) claim(content *eml.Message) {
	entities := []*eml.Entity{content.Root}
	if in := headerEntity(content); in != content.Root {
		entities = append(entities, in)
	}
	for _, e := range entities {
		o.claimed.Add(e)
	}
}

// headerEntity is the entity whose header fields protected content repeats:
// the content itself, or the message inside a message/rfc822.
func headerEntity(m *eml.Message) *eml.Entity {
	if m.Root.Kind() == eml.KindMessage {
		if in := m.Root.Embedded(); in != nil {
			return in
		}
	}
	return m.Root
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
	if content != nil && r.Authenticated() && marked(content) {
		protected = headerEntity(content)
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
		r.shown = shown(o.outer, content, protected, replaced, r.Outside.Dropped)
	}
	if r.shown == nil {
		r.shown = headersOnly(o.outer)
	}
}

// displayed are the fields that, when a message protects its headers, are only
// shown if they are among the protected ones (RFC 9788 section 4).
var displayed = []string{"from", "sender", "reply-to", "to", "cc", "subject", "date",
	"message-id", "in-reply-to", "references"}

// replace returns the fields to show from the protected entity, and notes the
// outer ones to leave out.
func (o *opener) replace(protected *eml.Entity) []string {
	r := o.res
	replaced := r.Outside.ProtectedHeaders
	for f := range o.outer.Header.All() {
		n := lower(f.Name())
		if slices.Contains(displayed, n) && !slices.Contains(replaced, n) && !slices.Contains(r.Outside.Dropped, n) {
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

// marked reports content that says it repeats the message's header fields
// (RFC 9788 section 2, and the drafts before it).
func marked(m *eml.Message) bool {
	_, params := m.Root.ContentType()
	return params.Get("protected-headers") != "" || params.Get("hp") != "" || m.Root.Kind() == eml.KindMessage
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

// shown builds the message to display: the outer header fields, without those
// dropped and with those named in replaced taken from the protected entity, over the content's MIME fields and
// body. Other fields the content carries are dropped, since nothing vouches for
// them.
func shown(outer *eml.Entity, content *eml.Message, protected *eml.Entity, replaced, dropped []string) *eml.Message {
	root := content.Root
	if marked(content) {
		root = headerEntity(content)
	}
	var head bytes.Buffer
	fromContent := make(map[string]bool, len(replaced))
	for _, n := range replaced {
		fromContent[n] = true
	}
	for f := range outer.Header.All() {
		name := lower(f.Name())
		if name == "" || name == "mime-version" || strings.HasPrefix(name, "content-") || fromContent[name] ||
			name == gossip || slices.Contains(dropped, name) {
			continue
		}
		head.Write(sender.FieldLine(f))
	}
	if protected != nil {
		for f := range protected.Header.All() {
			if fromContent[lower(f.Name())] {
				head.Write(sender.FieldLine(f))
			}
		}
	}
	head.WriteString("MIME-Version: 1.0\r\n")
	var body bytes.Buffer
	if _, err := root.WriteTo(&body); err != nil {
		return nil
	}
	m, err := eml.Parse(body.Bytes())
	if err != nil {
		return nil
	}
	h := &m.Root.Header
	for i := h.Len() - 1; i >= 0; i-- {
		if !strings.HasPrefix(lower(h.At(i).Name()), "content-") {
			h.Remove(i)
		}
	}
	body.Reset()
	if _, err := m.WriteTo(&body); err != nil {
		return nil
	}
	out, err := eml.Parse(append(head.Bytes(), body.Bytes()...))
	if err != nil {
		return nil
	}
	return out
}

// gossip is believed only from inside the encryption (Autocrypt Level 1), so
// the field outside is never shown.
const gossip = "autocrypt-gossip"

// headersOnly is what is shown when there is no content: the message's header
// fields over nothing.
func headersOnly(outer *eml.Entity) *eml.Message {
	var head bytes.Buffer
	for f := range outer.Header.All() {
		if name := lower(f.Name()); name != "" && name != "mime-version" && !strings.HasPrefix(name, "content-") && name != gossip {
			head.Write(sender.FieldLine(f))
		}
	}
	head.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n")
	m, err := eml.Parse(head.Bytes())
	if err != nil {
		return eml.NewMessage(&eml.Entity{})
	}
	return m
}
