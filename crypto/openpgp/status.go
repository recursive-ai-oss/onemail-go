package openpgp

import (
	"encoding/hex"
	"html"
	"slices"
	"strings"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/crypto/internal/sender"
)

// StatusHTML describes a result as a block of HTML to show above a message, or
// "" when there is no OpenPGP layer. Its class is "openpgp-status" and its
// data-level attribute is "ok" only when [Result.Verify] succeeds and the
// protected recipients, if any, name the reader, else "warning". Everything taken from the message or a certificate is escaped. It
// holds no script, style or link.
//
// Show it outside whatever displays the content, where the message cannot
// imitate it, and show only [Result.Message] as the message. [Render] does
// both.
func StatusHTML(r *Result) string {
	if r == nil || !r.IsOpenPGP() {
		return ""
	}
	var lines []string
	say := func(s string) {
		if !slices.Contains(lines, s) {
			lines = append(lines, s)
		}
	}
	for _, l := range r.Layers {
		if l.Kind == SignedDetached && l.Status == StatusMalformed {
			say("Not verified: the signature could not be read.")
		} else if !l.OK() && len(l.Signers) == 0 {
			say("Not verified: " + describe(l.Status) + ".")
		} else if l.Status == StatusMicalgMismatch || l.Status == StatusSignatureInvalid {
			say("Not verified: " + describe(l.Status) + ".")
		}
	}
	verified := r.Verify()
	signed := r.covering()
	for _, s := range r.Signers {
		who := "key " + hex.EncodeToString(s.KeyFingerprint)
		if len(s.KeyFingerprint) == 0 {
			who = "an unknown key"
		}
		if a := s.shownAddress(); a != "" {
			who = a + " (" + who + ")"
		}
		switch {
		case s.Unchecked():
			say("The signature of " + who + " was not checked: it takes more than the limit on signature checks.")
		case s.Certificate == nil && s.Status == pgp.StatusNoKey:
			say("Signed with " + who + ", which you have not supplied: nothing shows who wrote this.")
		case !s.Valid():
			say("The signature of " + who + " does not hold: " + s.Status.String() + ".")
		case s.OverEncrypted:
			say("Signed by " + who + " over encrypted data: nothing shows that the signer knew the content.")
		case s.SenderMatch != SenderMatches:
			say("Signed by " + who + ", whose key does not name the address this message is from.")
		default:
			say("Signed by " + who + ". The signature is valid.")
		}
		if s.Signature != nil && len(s.Signature.Warnings) > 0 {
			say("The signature uses weak algorithms.")
		}
	}
	if slices.ContainsFunc(r.Layers, func(l *Layer) bool { return l.keyIgnored }) {
		say("A public key came along with the signature and was not used.")
	}
	if r.Encrypted() && len(signed) == 0 {
		say("Encrypted but not signed: nothing shows who wrote it.")
	}
	if r.has(DefectUnauthenticatedEncryption) {
		say("The encryption does not show whether the content was altered.")
	}
	if r.depthReached {
		say("Not verified: the message has more layers than are opened.")
	}
	if r.has(DefectUnprotectedWrapper) {
		say("The message has other parts, which are not signed or encrypted and are not shown.")
	}
	if r.has(DefectTextOutsideArmor) {
		say("There is unprotected text around the signed or encrypted block, which is not shown.")
	}
	if r.has(DefectCharsetUnsigned) {
		say("The signature does not say which character set the text is in: some characters may not be what the signer wrote.")
	}
	if r.has(DefectProtectedSenderMismatch) {
		say("The signed headers give " + plainAddress(r.claimedAddress) + " as the sender, which the signer's key does not name. " +
			"Shown is " + plainAddress(r.outerAddress) + ", which the signed headers do not give.")
	}
	if r.has(DefectRecipientMismatch) {
		say("The signed list of recipients does not name you.")
	}
	if len(r.Signers) > 0 && !r.HeadersProtected() {
		say("The signature does not cover the headers shown for the message, such as its subject and date.")
	}
	level := "warning"
	if verified == nil && !r.has(DefectRecipientMismatch) {
		level = "ok"
	}
	var b strings.Builder
	b.WriteString(`<div class="openpgp-status" data-level="` + level + `">`)
	for _, line := range lines {
		b.WriteString("<p>" + html.EscapeString(line) + "</p>")
	}
	b.WriteString("</div>")
	return b.String()
}

// plainAddress is a, or words for it when it is not plainly an address.
func plainAddress(a string) string {
	if !sender.Plain(a) || len(a) > 100 {
		return "another address"
	}
	return a
}

// shownAddress is the signer's address if it is plainly one. A user ID is
// whatever the key's holder wrote, so no other text of it is put in the status
// block, where it could pass for the block's own words.
func (s *SignerResult) shownAddress() string {
	a := emailOf(s.Certificate, s.UserID)
	if a == "" && len(s.addresses) > 0 {
		a = s.addresses[0]
	}
	if !sender.Plain(a) || len(a) > 100 {
		return ""
	}
	return a
}

func describe(s Status) string {
	switch s {
	case StatusNoDecryptionKey:
		return "no key to decrypt it"
	case StatusDecryptionFailed:
		return "it could not be decrypted"
	case StatusNoSignature:
		return "it is neither signed nor encrypted"
	}
	return strings.ReplaceAll(string(s), "-", " ")
}
