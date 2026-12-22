package smime

import (
	"html"
	"slices"
	"strings"
	"unicode"
)

// StatusHTML describes a result as a block of HTML to show above a message, or
// "" when there is no S/MIME layer. Its class is "smime-status" and its
// data-level attribute is "ok" only when [Result.Verify] succeeds, else
// "warning". Everything taken from the message or a certificate is escaped. It
// holds no script, style or link.
//
// Show it outside whatever displays the content, where the message cannot
// imitate it.
func StatusHTML(r *Result) string {
	if r == nil || !r.IsSMIME() {
		return ""
	}
	var lines []string
	say := func(s string) {
		if !slices.Contains(lines, s) {
			lines = append(lines, s)
		}
	}
	encrypted, signed := false, false
	for _, l := range r.Layers {
		switch l.Kind {
		case Enveloped, AuthEnveloped:
			encrypted = true
			if l.Status == StatusDecrypted && !l.Authenticated {
				say("The encryption does not show whether the content was altered.")
			}
		case SignedDetached, SignedOpaque:
			signed = true
		}
		if !l.OK() {
			if l.Status == StatusUntrustedChain {
				say("The signer's certificate is not trusted: anyone can sign with a certificate naming any address.")
			} else {
				say("Not verified: " + describe(l.Status) + ".")
			}
		}
		for _, d := range l.Defects {
			if d.Code == DefectLegacyCipher {
				say("The message was encrypted with an outdated cipher.")
			}
		}
	}
	for _, s := range r.Signers {
		who := "an unnamed signer"
		if len(s.Addresses) > 0 {
			who = clean(strings.Join(s.Addresses, ", "))
		}
		switch {
		case !s.SignatureValid:
			say("The signature of " + who + " does not hold: " + describe(s.Status) + ".")
		case !s.Trusted:
			say("Signed by " + who + " with a certificate that is not trusted.")
		case s.SenderMatch != SenderMatches || r.untrustedSender:
			say("Signed by " + who + ", which is not the address this message is from.")
		default:
			say("Signed by " + who + ". The signature is valid and the certificate chains to a trusted root.")
			say("Whether the certificate has been revoked was not checked.")
		}
		if len(s.Weak) > 0 {
			say("The signature uses weak algorithms or an unsuitable certificate.")
		}
	}
	if encrypted && !signed {
		say("Encrypted but not signed: nothing shows who wrote it.")
	}
	// Headers inside the signed content are covered; the ones a mail program
	// shows for the message are not.
	if signed {
		say("The signature does not cover the headers shown for the message, such as its subject and date.")
	}
	if r.has(DefectUnprotectedWrapper) {
		say("The message has other parts, which are not signed or encrypted and are not shown.")
	}
	level := "warning"
	if r.Verify() == nil {
		level = "ok"
	}
	var b strings.Builder
	b.WriteString(`<div class="smime-status" data-level="` + level + `">`)
	for _, line := range lines {
		b.WriteString("<p>" + html.EscapeString(line) + "</p>")
	}
	b.WriteString("</div>")
	return b.String()
}

// clean drops control and direction-override characters, which could reorder
// the text around them.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	if len(s) > 200 {
		s = strings.ToValidUTF8(s[:200], "") + "..."
	}
	return s
}

func describe(s Status) string {
	switch s {
	case StatusContentModified:
		return "the content was changed after it was signed"
	case StatusNoDecryptionKey:
		return "no key to decrypt it"
	case StatusNoMatchingKey:
		return "it was not encrypted to you"
	}
	return strings.ReplaceAll(string(s), "-", " ")
}
