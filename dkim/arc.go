package dkim

import (
	"bytes"
	"context"
	"crypto"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/eml"
)

// maxSets is the longest ARC chain (RFC 8617 section 4.2.1).
const maxSets = 50

// ChainStatus is the validation status of an ARC chain, the cv= tag.
type ChainStatus string

// The statuses.
const (
	ChainNone ChainStatus = "none"
	ChainPass ChainStatus = "pass"
	ChainFail ChainStatus = "fail"
)

// ChainFailure says why a chain fails.
type ChainFailure string

// The failures. FailureNone goes with ChainNone and ChainPass.
const (
	FailureNone                   ChainFailure = "none"
	FailureTooManySets            ChainFailure = "too-many-sets"
	FailureLatestSealSaysFail     ChainFailure = "latest-seal-says-fail"
	FailureIncompleteSet          ChainFailure = "incomplete-set"
	FailureInstanceSequence       ChainFailure = "instance-sequence"
	FailureInvalidChainValidation ChainFailure = "invalid-chain-validation"
	FailureInvalidHeader          ChainFailure = "invalid-header"
	FailureMessageSignature       ChainFailure = "message-signature-failed"
	FailureSeal                   ChainFailure = "seal-failed"
)

// ArcSet is one ARC set: what one intermediary added.
type ArcSet struct {
	Instance int
	// ChainValidation is the seal's cv= as written.
	ChainValidation ChainStatus
	// SealDomain is the seal's d=.
	SealDomain string
	// AuthenticationResults is the ARC-Authentication-Results value after its
	// instance tag, unfolded.
	AuthenticationResults string
	// MessageSignature and Seal are nil where they were not checked.
	MessageSignature, Seal *Result
}

// Chain is the outcome of validating a message's ARC chain (RFC 8617 section
// 5.2). A pass says that the sealers vouch for what they saw, not that they are
// to be believed.
type Chain struct {
	Status  ChainStatus
	Failure ChainFailure
	// Detail says more about a failure.
	Detail string
	// FailedInstance is the set at fault, 0 when there is none.
	FailedInstance int
	// InstanceCount is the highest instance.
	InstanceCount int
	// OldestPass is the lowest instance from which every message signature
	// verifies, 0 when all do, and -1 when it was not determined.
	OldestPass int
	Sets       []ArcSet
}

// AuthResult returns the chain as an RFC 8601 method result, with header.d of
// the newest seal for a passing chain.
func (c Chain) AuthResult() eml.AuthResult {
	a := eml.AuthResult{Method: "arc", Result: string(c.Status)}
	if c.Status == ChainFail {
		a.Reason = string(c.Failure)
	}
	// A passing chain has checked every seal's d= to be a domain name.
	if c.Status == ChainPass && len(c.Sets) > 0 {
		a.Properties = append(a.Properties, eml.AuthProperty{Type: "header", Name: "d", Value: c.Sets[len(c.Sets)-1].SealDomain})
	}
	if c.OldestPass > 0 {
		a.Properties = append(a.Properties, eml.AuthProperty{Type: "header", Name: "oldest-pass", Value: strconv.Itoa(c.OldestPass)})
	}
	return a
}

// String returns the method result, such as "arc=pass".
func (c Chain) String() string { return methodString(c.AuthResult()) }

func (c *Chain) fail(f ChainFailure, instance int, detail string) {
	c.Status, c.Failure, c.FailedInstance, c.Detail = ChainFail, f, instance, detail
}

// arcFields are the positions of one set's fields.
type arcFields struct {
	seal, signature, results int // -1 when missing
	sealTags                 Tags
}

var arcNames = [3]string{"arc-seal", "arc-message-signature", "arc-authentication-results"}

// instanceOf reads the instance of an ARC field: the i= tag of a seal or message
// signature, or the leading "i=" of an authentication results field.
func instanceOf(m *message, at, kind int) (instance int, tags Tags, results string, ok bool, detail string) {
	value, _ := m.value(at)
	var number string
	if kind == 2 {
		head, rest, found := bytes.Cut(value, []byte{';'})
		name, n, eq := bytes.Cut(head, []byte{'='})
		if !found || !eq || string(bytes.Trim(name, fws)) != "i" {
			return 0, nil, "", false, "ARC-Authentication-Results does not start with i="
		}
		number = string(bytes.Trim(n, fws))
		unfolded := strings.ReplaceAll(strings.ReplaceAll(string(rest), "\r\n", ""), "\n", "")
		results = strings.Trim(unfolded, fws)
	} else {
		t, err := ParseTags(value)
		if err != nil {
			return 0, nil, "", false, "malformed tag list in " + arcNames[kind]
		}
		tags = t
		number, _ = t.Get("i")
	}
	n, isNumber := decimal(number)
	if !isNumber || n < 1 {
		return 0, tags, "", false, "bad instance in " + arcNames[kind]
	}
	return int(min(n, maxSets+1)), tags, results, true, ""
}

// VerifyARC validates the ARC chain of a message, given as the bytes received.
// The error is only that of ctx.
func VerifyARC(ctx context.Context, msg []byte, opts ...Option) (Chain, error) {
	c := newConfig(opts)
	m, ok := splitMessage(msg, c.limits.MaxHeaderFields)
	chain := verifyChain(ctx, c, m, ok)
	return chain, ctx.Err()
}

func verifyChain(ctx context.Context, c *config, m *message, complete bool) (chain Chain) {
	chain = Chain{Status: ChainNone, Failure: FailureNone, OldestPass: -1}
	if !complete {
		chain.fail(FailureInvalidHeader, 0, "too many header fields")
		return chain
	}
	count := 0
	for _, n := range arcNames {
		count = max(count, len(m.byName[n]))
	}
	if count == 0 {
		return chain
	}
	if count > maxSets {
		chain.InstanceCount = count
		chain.fail(FailureTooManySets, 0, "more than 50 sets")
		return chain
	}

	// Collect the sets.
	var fields [maxSets + 1]*arcFields
	var sets [maxSets + 1]ArcSet
	highest, trouble, troubleAt, troubleDetail := 0, FailureNone, 0, ""
	note := func(f ChainFailure, instance int, detail string) {
		if trouble == FailureNone {
			trouble, troubleAt, troubleDetail = f, instance, detail
		}
	}
	for kind, name := range arcNames {
		for _, at := range m.byName[name] {
			n, tags, results, ok, detail := instanceOf(m, at, kind)
			if !ok {
				note(FailureInvalidHeader, 0, detail)
				continue
			}
			if n > maxSets {
				chain.fail(FailureTooManySets, 0, "instance over 50")
				return chain
			}
			if fields[n] == nil {
				fields[n] = &arcFields{seal: -1, signature: -1, results: -1}
				sets[n] = ArcSet{Instance: n}
			}
			f := fields[n]
			slot := [...]*int{&f.seal, &f.signature, &f.results}[kind]
			if *slot >= 0 {
				note(FailureIncompleteSet, n, "two "+name+" fields for one instance")
				continue
			}
			*slot = at
			highest = max(highest, n)
			switch kind {
			case 0:
				f.sealTags = tags
				cv, _ := tags.Get("cv")
				sets[n].ChainValidation = ChainStatus(cv)
				sets[n].SealDomain, _ = tags.Get("d")
			case 2:
				sets[n].AuthenticationResults = results
			}
		}
	}
	chain.InstanceCount = highest
	defer func() {
		for n := 1; n <= highest; n++ {
			if fields[n] != nil {
				chain.Sets = append(chain.Sets, sets[n])
			}
		}
	}()
	if highest > 0 && sets[highest].ChainValidation == ChainFail {
		chain.fail(FailureLatestSealSaysFail, highest, "the newest seal says cv=fail")
		return chain
	}
	if trouble != FailureNone {
		chain.fail(trouble, troubleAt, troubleDetail)
		return chain
	}
	for n := 1; n <= highest; n++ {
		f := fields[n]
		if f == nil {
			chain.fail(FailureInstanceSequence, n, "an instance is missing")
			return chain
		}
		if f.seal < 0 || f.signature < 0 || f.results < 0 {
			chain.fail(FailureIncompleteSet, n, "a field of the set is missing")
			return chain
		}
	}
	for n := 1; n <= highest; n++ {
		want := ChainPass
		if n == 1 {
			want = ChainNone
		}
		if sets[n].ChainValidation != want {
			chain.fail(FailureInvalidChainValidation, n, "cv= must be "+string(want))
			return chain
		}
	}

	v := &verifier{config: c, m: m}
	signature := func(n int) *Result {
		at := fields[n].signature
		r := &Result{HeaderName: "ARC-Message-Signature", Index: slices.Index(m.byName["arc-message-signature"], at),
			Instance: n, Timing: TimeValid, BodyLength: -1, Header: Range{m.fields[at].start, m.fields[at].end}}
		v.signature(ctx, r, at, true)
		sets[n].MessageSignature = r
		return r
	}
	if r := signature(highest); !r.Pass() {
		chain.fail(FailureMessageSignature, highest, string(r.Reason)+": "+r.Detail)
		return chain
	}
	oldest := 0
	if !c.noOldestPass {
		for n := highest - 1; n >= 1 && ctx.Err() == nil; n-- {
			if !signature(n).Pass() && oldest == 0 {
				oldest = n + 1
			}
		}
	}
	for n := highest; n >= 1 && ctx.Err() == nil; n-- {
		f := fields[n]
		var picked []int
		for j := 1; j < n; j++ {
			picked = append(picked, fields[j].results, fields[j].signature, fields[j].seal)
		}
		picked = append(picked, f.results, f.signature)
		at := f.seal
		r := &Result{HeaderName: "ARC-Seal", Index: slices.Index(m.byName["arc-seal"], at), Instance: n,
			Timing: TimeValid, BodyLength: -1, Header: Range{m.fields[at].start, m.fields[at].end}}
		v.seal(ctx, r, at, f.sealTags, picked)
		sets[n].Seal = r
		if !r.Pass() {
			chain.fail(FailureSeal, n, string(r.Reason)+": "+r.Detail)
			return chain
		}
	}
	chain.Status = ChainPass
	if !c.noOldestPass {
		chain.OldestPass = oldest
	}
	return chain
}

// seal verifies the ARC-Seal at field at over the picked fields (RFC 8617
// section 5.1.1). Seals always use relaxed header canonicalisation.
func (v *verifier) seal(ctx context.Context, r *Result, at int, tags Tags, picked []int) {
	get := func(n string) string { s, _ := tags.Get(n); return s }
	r.Domain, r.Selector = get("d"), get("s")
	bTag, _ := tags.find("b")
	b64 := stripFWS(bTag.Value)
	r.Hint = hint(b64)
	r.HeaderCanonicalization = Relaxed
	for _, n := range []string{"a", "b", "cv", "d", "s"} {
		if _, ok := tags.Get(n); !ok {
			r.fail(StatusNeutral, ReasonMissingTag, "no "+n+"= tag")
			return
		}
	}
	for _, n := range []string{"h", "bh", "l"} {
		if _, ok := tags.Get(n); ok {
			r.fail(StatusNeutral, ReasonInvalidTagValue, "a seal has no "+n+"= tag")
			return
		}
	}
	switch a := Algorithm(get("a")); a {
	case RSASHA256, Ed25519SHA256:
		r.Algorithm = a
	case RSASHA1:
		r.Algorithm = a
		r.fail(StatusFail, ReasonSHA1Refused, "ARC does not accept rsa-sha1")
		return
	default:
		r.fail(StatusNeutral, ReasonUnsupportedAlgorithm, "unknown a= algorithm")
		return
	}
	if t, ok := tags.Get("t"); ok {
		n, ok := decimal(t)
		if !ok {
			r.fail(StatusNeutral, ReasonInvalidTagValue, "t= is not a number")
			return
		}
		r.SignedAt = time.Unix(n, 0).UTC()
	}
	if !isDomain(r.Domain) || !isDomain(r.Selector) {
		r.fail(StatusNeutral, ReasonInvalidDomain, "d= or s= is not a domain name")
		return
	}
	var sig []byte
	var err error
	if len(b64) <= base64.StdEncoding.EncodedLen(maxSignatureBytes) {
		sig, err = base64.StdEncoding.DecodeString(b64)
	}
	if err != nil || len(sig) == 0 || len(sig) > maxSignatureBytes {
		r.fail(StatusNeutral, ReasonMalformedSignature, "b= is not a signature")
		return
	}
	for _, i := range picked {
		r.CoveredHeaders = append(r.CoveredHeaders, Range{v.m.fields[i].start, v.m.fields[i].end})
	}
	keys := v.keys(ctx, r, crypto.SHA256, "")
	if keys == nil {
		return
	}
	_, valueAt := v.m.value(at)
	digest := signatureHash(v.m, crypto.SHA256, picked, emptied(v.m.raw(at), valueAt, bTag), Relaxed)
	for _, k := range keys {
		r.KeyBits = k.Bits
		if verifyDigest(k.key, crypto.SHA256, digest, sig) {
			r.Status, r.Reason = StatusPass, ReasonNone
			return
		}
	}
	r.fail(StatusFail, ReasonSignatureMismatch, "the signature does not match")
}
