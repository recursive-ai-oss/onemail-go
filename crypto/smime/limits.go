package smime

import (
	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/der"
)

// withinLimits bounds the certificates and revocation data of a CMS message
// before any of them is parsed: they are a stranger's, and what matching and
// verifying them costs grows with their number times their size. A message too
// broken to walk passes, for the parser to report.
func (o *opener) withinLimits(l *Layer, data []byte) bool {
	certificates, revocation := carriedData(data, o.policy.Limits.MaxDepth, o.policy.Limits.MaxElements)
	if len(revocation)+len(o.cfg.crls)+len(o.cfg.ocsp) > 0 {
		o.res.revocationData = true
	}
	lim := o.cfg.limits
	ok := within(certificates,
		pick(lim.MaxCertificates, defaultCertificates, unlimited),
		pick(lim.MaxCertificateBytes, defaultCertificateBytes, unlimited),
		pick(lim.MaxCertificateTotalBytes, defaultCertificateTotal, unlimited)) &&
		within(revocation,
			pick(lim.MaxRevocationItems, defaultRevocationItems, unlimited),
			unlimited,
			pick(lim.MaxRevocationBytes, defaultRevocationBytes, unlimited))
	if !ok {
		l.fail(StatusLimitExceeded, onecrypto.ErrLimit)
	}
	return ok
}

func within(items []der.Element, count, each, together int) bool {
	if len(items) > count {
		return false
	}
	total := 0
	for _, it := range items {
		if len(it.Raw) > each || len(it.Raw) > together-total {
			return false
		}
		total += len(it.Raw)
	}
	return true
}

// carriedData finds the certificates and revocation data of a SignedData (RFC
// 5652 section 5.1) or of the originator information of an enveloped message
// (sections 6.1, and RFC 5083 section 2.1).
func carriedData(data []byte, depth, elements int) (certificates, revocation []der.Element) {
	info, err := der.Options{MaxDepth: depth, MaxElements: elements}.Decode(data)
	if err != nil {
		return nil, nil
	}
	f, err := info.Children()
	if err != nil || len(f) != 2 {
		return nil, nil
	}
	contentType, err := f[0].OID()
	if err != nil {
		return nil, nil
	}
	body, err := f[1].Explicit()
	if err != nil {
		return nil, nil
	}
	fields, err := body.Children()
	if err != nil {
		return nil, nil
	}
	switch {
	case contentType.Equal(oidSignedData):
		// version, digestAlgorithms and encapContentInfo come first.
		fields = fields[min(3, len(fields)):]
	case contentType.Equal(oidEnvelopedData), contentType.Equal(oidAuthEnvelopedData):
		if len(fields) < 2 || !fields[1].IsContext(0) {
			return nil, nil
		}
		if fields, err = fields[1].Children(); err != nil {
			return nil, nil
		}
	default:
		return nil, nil
	}
	for _, field := range fields {
		var into *[]der.Element
		switch {
		case field.IsContext(0):
			into = &certificates
		case field.IsContext(1):
			into = &revocation
		default:
			continue
		}
		items, err := field.Children()
		if err != nil {
			continue
		}
		*into = append(*into, items...)
	}
	return certificates, revocation
}

// attributesWithinLimit bounds the attributes of the signers: they are hashed
// again for every certificate tried.
func (o *opener) attributesWithinLimit(l *Layer, sd *cms.SignedData) bool {
	left := pick(o.cfg.limits.MaxAttributeBytes, defaultAttributeBytes, unlimited)
	for _, s := range sd.Signers {
		left -= len(s.SignedAttributesDER())
		for _, a := range s.UnsignedAttributes {
			for _, v := range a.Values {
				left -= len(v)
			}
		}
		if left < 0 {
			l.fail(StatusLimitExceeded, onecrypto.ErrLimit)
			return false
		}
	}
	return true
}
