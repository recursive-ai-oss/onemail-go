package smime

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/internal/bound"
	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Open unwraps the S/MIME layers of a message, outermost first: signatures are
// verified and content is decrypted and decompressed. Each further layer must
// be the whole content of the one around it. If the message itself is
// not S/MIME but a multipart holding an S/MIME part, the first such part is
// opened and the parts beside it are reported as unprotected. Attached messages
// are not looked into.
//
// What is wrong with a message is told by the result, never by the error. The
// error reports only that the message's bytes could not be read.
//
// The message is held in memory, as is the content of each layer.
func Open(m *eml.Message, opts ...OpenOption) (*Result, error) {
	if m == nil || m.Root == nil {
		return nil, errors.New("smime: no message")
	}
	var cfg openConfig
	for _, o := range opts {
		o(&cfg)
	}
	o := &opener{cfg: cfg, policy: cfg.limits.policy(cfg.policy), res: &Result{}, outer: m.Root,
		left: cfg.limits.content(), signersLeft: cfg.limits.signers()}
	o.from.Add(m.Root)
	if err := o.run(m); err != nil {
		return nil, err
	}
	o.res.source = m
	o.res.build()
	return o.res, nil
}

// readError marks a failure to read the input, as against damage in it.
type readError struct{ err error }

func (e readError) Error() string { return "smime: reading the message: " + e.err.Error() }
func (e readError) Unwrap() error { return e.err }

func (o *opener) run(m *eml.Message) error {
	r := o.res
	r.Outside.Headers = headerNames(o.outer)
	msg := m
	bad := false // a signature does not hold
	var content *eml.Message
	for {
		// Only the message itself is searched for a part to open. Inside a layer
		// the content is the next layer or it is the content: a part further in
		// belongs to what was signed or encrypted (RFC 8551 section 3.7).
		e, how, beside := msg.Root, classify(msg.Root), []*eml.Entity(nil)
		if len(r.Layers) == 0 {
			e, how, beside = find(msg.Root)
		}
		if how == notSMIME {
			break
		}
		if len(r.Layers) >= o.cfg.limits.depth() {
			r.depthReached = true
			r.Defects = append(r.Defects, defect(DefectDepthLimit))
			break
		}
		if e != msg.Root {
			if !r.has(DefectUnprotectedWrapper) {
				r.Defects = append(r.Defects, defect(DefectUnprotectedWrapper))
			}
			r.Outside.Parts = append(r.Outside.Parts, beside...)
		}
		layer := &Layer{Entity: e, CoveredOffset: -1}
		r.Layers = append(r.Layers, layer)
		if len(r.Layers) == 1 {
			o.left = bound.Content(e, o.left, o.cfg.limits.MaxDecompressionRatio)
		}
		var inner [][]byte
		var err error
		if how == multipartSigned {
			var signed []byte
			if signed, err = o.detached(layer, e); signed != nil {
				inner = [][]byte{signed}
			}
		} else {
			inner, err = o.pkcs7(layer, e, how)
		}
		if err != nil {
			return err
		}
		// The content of every layer stays reachable, so one budget covers all.
		size := int64(0)
		for _, p := range inner {
			size += int64(len(p))
		}
		if size > o.left {
			layer.fail(StatusLimitExceeded, onecrypto.ErrLimit)
			inner = nil
		}
		o.left -= size
		var next *eml.Message
		if inner != nil {
			if next, err = o.parseContent(layer, inner); err != nil {
				return err
			}
		}
		if layer.signed() {
			// A sound signature, whether or not its signer is trusted.
			sound := layer.OK() || layer.Status.soundSignature()
			bad = bad || !sound
			covered := next
			if !sound {
				covered = nil
			}
			r.Signers = append(r.Signers, layer.Signers...)
			if covered != nil {
				r.Outside.ProtectedHeaders = append(r.Outside.ProtectedHeaders, headerNames(signedHeaders(covered))...)
			}
		}
		if next != nil {
			o.claim(next)
		}
		if next == nil {
			break
		}
		content, msg = next, next
		r.contentSource = o.source
	}
	r.markOverEncrypted()
	for _, s := range r.Signers {
		o.judgeSender(s)
	}
	if bad {
		r.Unverified = content
	} else {
		r.Content = content
	}
	return nil
}

type opener struct {
	cfg    openConfig
	policy *policy.Policy
	res    *Result
	outer  *eml.Entity
	// from holds the authors of the message, claimed those that protected
	// content names itself.
	from, claimed sender.Authors
	// What is left of the content and signer limits.
	left int64
	// source is what the content read last was read from.
	source      *io.SectionReader
	signersLeft int
}

const (
	notSMIME = iota
	multipartSigned
	pkcs7Mime
	pkcs7ByName
)

// classify says how e is S/MIME, if it is.
func classify(e *eml.Entity) int {
	ct, params := e.ContentType()
	switch ct {
	case "application/pkcs7-mime", "application/x-pkcs7-mime":
		if e.Kind() == eml.KindLeaf {
			return pkcs7Mime
		}
	case "application/octet-stream":
		if e.Kind() == eml.KindLeaf && hasSuffixFold(e.FileName(), ".p7m") {
			return pkcs7ByName
		}
	case "multipart/signed":
		if e.Kind() != eml.KindMultipart {
			break
		}
		protocol := lower(params.Get("protocol"))
		if isSignatureType(protocol) {
			return multipartSigned
		}
		if parts := e.Parts(); protocol != "application/pgp-signature" && len(parts) > 1 && looksSignature(parts[1]) {
			return multipartSigned
		}
	}
	return notSMIME
}

func isSignatureType(ct string) bool {
	return ct == "application/pkcs7-signature" || ct == "application/x-pkcs7-signature"
}

func looksSignature(e *eml.Entity) bool {
	ct, _ := e.ContentType()
	return isSignatureType(ct) || hasSuffixFold(e.FileName(), ".p7s")
}

// find returns the first S/MIME entity at or below root, in document order, how
// it is S/MIME, and every part beside it or beside a multipart around it.
func find(root *eml.Entity) (*eml.Entity, int, []*eml.Entity) {
	type node struct {
		e  *eml.Entity
		up *node
	}
	stack := []*node{{e: root}}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if how := classify(n.e); how != notSMIME {
			var beside []*eml.Entity
			for c := n; c.up != nil; c = c.up {
				for _, p := range c.up.e.Parts() {
					if p != c.e {
						beside = append(beside, p)
					}
				}
			}
			return n.e, how, beside
		}
		if n.e.Kind() == eml.KindMultipart {
			for _, p := range slices.Backward(n.e.Parts()) {
				stack = append(stack, &node{e: p, up: n})
			}
		}
	}
	return nil, notSMIME, nil
}

// parseContent reads protected bytes as a MIME entity.
func (o *opener) parseContent(layer *Layer, pieces [][]byte) (*eml.Message, error) {
	if !looksMIME(pieces[0]) {
		layer.Defects = append(layer.Defects, defect(DefectContentNotMIME))
		pieces = append([][]byte{[]byte("Content-Type: application/octet-stream\r\n\r\n")}, pieces...)
	}
	m, source, err := bound.Parse(pieces...)
	o.source = source
	if err != nil {
		return nil, readError{err}
	}
	return m, nil
}

func looksMIME(data []byte) bool {
	if bytes.HasPrefix(data, []byte("\r\n")) || bytes.HasPrefix(data, []byte("\n")) {
		return true
	}
	i := 0
	for i < len(data) && data[i] > ' ' && data[i] < 0x7F && data[i] != ':' {
		i++
	}
	if i == 0 {
		return false
	}
	// RFC 5322 section 4.5: obsolete headers allow space before the colon.
	for i < len(data) && (data[i] == ' ' || data[i] == '\t') {
		i++
	}
	return i < len(data) && data[i] == ':'
}

// signedHeaders is the entity whose header fields a signature covers: the
// signed entity, or the message inside a signed message/rfc822.
func signedHeaders(m *eml.Message) *eml.Entity {
	if m.Root.Kind() == eml.KindMessage {
		if in := m.Root.Embedded(); in != nil {
			return in
		}
	}
	return m.Root
}

func headerNames(e *eml.Entity) []string {
	var names []string
	seen := map[string]bool{}
	for f := range e.Header.All() {
		name := lower(f.Name())
		if name == "" || name == "mime-version" || strings.HasPrefix(name, "content-") || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// readLimited reads content of at most limit bytes; over reports more.
func readLimited(c item.Content, limit int64) (data []byte, over bool, err error) {
	if c == nil {
		return nil, false, nil
	}
	rc, err := c.Open()
	if err != nil {
		return nil, false, err
	}
	defer rc.Close()
	data, err = io.ReadAll(io.LimitReader(rc, limit+1))
	if int64(len(data)) > limit {
		return nil, true, nil
	}
	return data, false, err
}

// lower folds ASCII only.
func lower(s string) string { return sender.Fold(s) }

func hasSuffixFold(s, suffix string) bool { return strings.HasSuffix(lower(s), suffix) }
