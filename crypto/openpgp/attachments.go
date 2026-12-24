package openpgp

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onemail/crypto/internal/bound"
	"recursiveai.org/go/onemail/eml"
)

type part struct {
	e    *eml.Entity
	path string
}

// leaves lists the parts of a multipart tree in document order. Attached
// messages are not entered.
func leaves(root *eml.Entity) []part {
	var out []part
	stack := []part{{e: root}}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if p.e.Kind() != eml.KindMultipart {
			if p.path == "" {
				p.path = "1"
			}
			out = append(out, p)
			continue
		}
		parts := p.e.Parts()
		for i, child := range slices.Backward(parts) {
			path := strconv.Itoa(i + 1)
			// A path past this length names no part anyone would look for.
			if p.path != "" && len(p.path) < 200 {
				path = p.path + "." + path
			}
			stack = append(stack, part{child, path})
		}
	}
	return out
}

// attachments lists the attached keys and OpenPGP data of the message and of
// its protected content.
func (o *opener) attachments(outer *eml.Entity, content *eml.Message) {
	keyParts := 0
	scan := func(root *eml.Entity, protected bool) {
		for _, p := range leaves(root) {
			if p.e.Kind() != eml.KindLeaf {
				continue
			}
			ct, _ := p.e.ContentType()
			name := p.e.FileName()
			disposition, _ := p.e.Disposition()
			ln := lower(name)
			asc := strings.HasSuffix(ln, ".asc")
			keys := ct == "application/pgp-keys"
			data := asc || strings.HasSuffix(ln, ".pgp") || strings.HasSuffix(ln, ".gpg")
			if !keys && (!data || ct != "application/octet-stream" && lower(disposition) != "attachment") {
				continue
			}
			head := peek(p.e, 4096)
			if keys || asc && bytes.Contains(head, []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----")) {
				if keyParts >= maxKeyParts {
					if !o.res.has(DefectAttachmentLimit) {
						o.res.Defects = append(o.res.Defects, defect(DefectAttachmentLimit))
					}
					continue
				}
				keyParts++
				raw, over, err := readLimited(p.e.Content(), int64(o.cfg.limits.certificate()))
				if over && !o.res.has(DefectAttachmentLimit) {
					o.res.Defects = append(o.res.Defects, defect(DefectAttachmentLimit))
				}
				if err != nil || over {
					continue
				}
				certs, err := ParseUntrustedCertificates(raw, o.cfg.limits)
				if errors.Is(err, onecrypto.ErrLimit) && !o.res.has(DefectAttachmentLimit) {
					o.res.Defects = append(o.res.Defects, defect(DefectAttachmentLimit))
				}
				// A key that is there and cannot be read is not no key.
				if errors.Is(err, onecrypto.ErrUnsupported) && !o.res.has(DefectAttachmentUnsupported) {
					o.res.Defects = append(o.res.Defects, defect(DefectAttachmentUnsupported))
				}
				if err != nil || len(certs) == 0 {
					continue
				}
				path := p.path
				if protected {
					path = "protected:" + path
				}
				o.res.Keys = append(o.res.Keys, AttachedKey{Name: name, Path: path, Entity: p.e, FromProtected: protected, Certificates: certs})
				continue
			}
			if isMessage(head) {
				path := p.path
				if protected {
					path = "protected:" + path
				}
				o.res.Attachments = append(o.res.Attachments, Attachment{Name: name, Path: path, Entity: p.e})
			}
		}
	}
	// The structure of a layer is not an attachment of the message.
	if len(o.res.Layers) == 0 {
		scan(outer, false)
		return
	}
	for _, e := range o.res.Outside.Parts {
		scan(e, false)
	}
	if content != nil {
		scan(content.Root, true)
	}
}

func peek(e *eml.Entity, n int) []byte {
	c := e.Content()
	if c == nil {
		return nil
	}
	rc, err := c.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	buf := make([]byte, n)
	read := 0
	for read < n {
		m, err := rc.Read(buf[read:])
		read += m
		if err != nil || m == 0 {
			break
		}
	}
	return buf[:read]
}

// isMessage reports data that starts like an OpenPGP message.
func isMessage(head []byte) bool {
	if len(head) == 0 {
		return false
	}
	if head[0]&0x80 == 0 {
		return bytes.Contains(head, []byte(beginMessage))
	}
	tag := packet.Tag(head[0] & 0x3f)
	if head[0]&0x40 == 0 {
		tag = packet.Tag(head[0]>>2) & 0x0f
	}
	switch tag {
	case packet.TagPublicKeySessionKey, packet.TagSymmetricKeySessionKey, packet.TagOnePassSignature,
		packet.TagCompressedData, packet.TagLiteralData:
		return true
	}
	return false
}

// AttachmentResult is an opened attachment.
type AttachmentResult struct {
	// Name is the file name without its .pgp, .gpg or .asc suffix.
	Name string
	// Data is the content; nil unless Layer succeeded.
	Data  []byte
	Layer *Layer
}

// Authenticated reports a valid signature by a certificate the caller gave.
// The file name is not covered by it.
func (a *AttachmentResult) Authenticated() bool {
	return a.Layer.OK() && slices.ContainsFunc(a.Layer.Signers, (*SignerResult).Valid)
}

// OpenAttachment decrypts an attachment that holds an OpenPGP message, armored
// or binary, and verifies the signatures inside. The result's Data is nil when
// the layer did not succeed. The error reports only that the part could not be
// read. Signers are not compared with the sender.
// A signature that names its recipients verifies only when the attachment is
// itself encrypted to one of them.
func OpenAttachment(e *eml.Entity, opts ...OpenOption) (*AttachmentResult, error) {
	if e == nil {
		return nil, errors.New("openpgp: no attachment")
	}
	o := newOpener(opts)
	name := e.FileName()
	for _, s := range []string{".pgp", ".gpg", ".asc"} {
		if strings.HasSuffix(lower(name), s) {
			name = name[:len(name)-len(s)]
			break
		}
	}
	l := &Layer{Kind: Encrypted, Entity: e, CoveredOffset: -1, Protection: pgp.ProtectionNone}
	a := &AttachmentResult{Name: name, Layer: l}
	data, over, err := readLimited(e.Content(), o.cfg.limits.armored())
	if err != nil {
		return nil, readError{err}
	}
	if over {
		l.fail(StatusLimitExceeded, errArmored)
		return a, nil
	}
	if data, err = o.dearmor(data); err != nil {
		l.fail(statusOf(err), err)
		return a, nil
	}
	o.budget = bound.Content(e, o.budget, o.cfg.limits.MaxDecompressionRatio)
	plain := o.message(l, data, true)
	if l.Protection == pgp.NotEncrypted {
		l.Kind = InlineMessage
	}
	o.identify(l)
	for _, s := range l.Signers {
		if s.Certificate == nil {
			s.SenderMatch = NoCertificate
		}
	}
	if l.OK() {
		a.Data = plain.Bytes()
	}
	return a, nil
}
