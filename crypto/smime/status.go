package smime

import (
	"html"
	"slices"
	"strings"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onemail/crypto/internal/sender"
)

// StatusHTML describes a result as a block of HTML to show above a message, or
// "" when there is no S/MIME layer. Its class is "smime-status" and its
// data-level attribute is "ok" only when [Result.Verify] succeeds, else
// "warning". The only text it takes from a certificate is the plain mail
// addresses of one that chains to a root, escaped: a trusted one, or one whose
// revocation status alone is missing. Other signers are not named. It holds no script, style or link.
//
// [Render] puts the block above what is to be shown, which is
// [Result.Message].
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
			if l.Status == StatusUntrustedChain && slices.ContainsFunc(l.Signers, revoked) {
				say("A signer's certificate has been revoked.")
			} else if l.Status == StatusUntrustedChain {
				say("The signer's certificate is not trusted: anyone can sign with a certificate naming any address.")
			} else if l.Status == StatusRevocationUnknown {
				say("Not verified: whether a signer's certificate has been revoked could not be checked.")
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
	// Whether any signature was made over the content itself.
	written := slices.ContainsFunc(r.Signers, func(s *SignerResult) bool { return !s.OverEncrypted })
	for _, s := range r.Signers {
		// Only a certificate that chains to a root is quoted: anyone can put
		// any text into one of their own.
		who := "an unnamed signer"
		if quoted(s) {
			who = named(s.Addresses)
		}
		mismatch := s.SenderMatch != SenderMatches || r.untrustedSender
		switch {
		case !s.SignatureValid:
			say("The signature of " + who + " does not hold: " + describe(s.Status) + ".")
		case revoked(s):
			say("The certificate of " + who + " has been revoked.")
		case s.Status == StatusLimitExceeded:
			say("The certificate of " + who + " was not judged: it takes more than the limit on signature checks.")
		case !quoted(s) && s.OverEncrypted:
			say("The encrypted form of the message was signed with a certificate that is not trusted.")
		case !quoted(s):
			say("Signed by " + who + " with a certificate that is not trusted.")
		case s.OverEncrypted && written:
			line := "An outer signature, over the message as encrypted, is by " + who
			if mismatch {
				line += ", which is not the address this message is from"
			}
			say(line + ".")
		case s.OverEncrypted:
			say("A signature by " + who + " was made over the encrypted message, not over what is inside: " +
				"its signer need not know what it says.")
		case mismatch:
			say("Signed by " + who + ", which is not the address this message is from.")
		case unchecked(s):
			say("Signed by " + who + ".")
		default:
			say("Signed by " + who + ". The signature is valid and the certificate chains to a trusted root.")
			switch {
			case s.Revocation == cms.RevocationGood:
				say("By the revocation data available, the certificate has not been revoked.")
			case r.revocationData:
				say("Whether the certificate has been revoked could not be determined.")
			default:
				say("Whether the certificate has been revoked was not checked.")
			}
		}
		if s.SignatureValid && unchecked(s) {
			say("Whether the certificate of " + who + " has been revoked could not be checked.")
		}
		if len(s.Weak) > 0 {
			say("The signature uses weak algorithms or an unsuitable certificate.")
		}
	}
	switch {
	case encrypted && !signed:
		say("Encrypted but not signed: nothing shows who wrote it.")
	case encrypted && r.onlyCiphertextSigned():
		say("Nothing shows who wrote the encrypted content.")
	}
	// Headers inside the signed content are covered; the ones a mail program
	// shows for the message are not.
	if signed && !r.headersShown {
		say("The signature does not cover the headers shown for the message, such as its subject and date.")
	}
	if r.depthReached {
		say("Not verified: the message has more layers than are opened.")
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
		line = html.EscapeString(line)
		for _, s := range r.Signers {
			if who := named(s.Addresses); quoted(s) && !isASCII(who) {
				who = html.EscapeString(who)
				line = strings.Replace(line, who, "<bdi>"+who+"</bdi>", 1)
			}
		}
		b.WriteString("<p>" + line + "</p>")
	}
	b.WriteString("</div>")
	return b.String()
}

func unchecked(s *SignerResult) bool { return s.Chain == cms.ChainRevocationUnknown }

func quoted(s *SignerResult) bool { return s.Trusted || unchecked(s) }

func revoked(s *SignerResult) bool {
	return s.SignatureValid && s.Revocation == cms.RevocationRevoked
}

// named lists the addresses of a certificate that are fit to show.
func named(addresses []string) string {
	var list []string
	for _, a := range addresses {
		if sender.Plain(a) && len(list) < 5 {
			list = append(list, a)
		}
	}
	if len(list) == 0 {
		return "an unnamed signer"
	}
	return strings.Join(list, ", ")
}

func isASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r >= 0x80 })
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
