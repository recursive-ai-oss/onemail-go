package sasl

import (
	"crypto"
	"crypto/tls"
	"crypto/x509"
)

// ChannelBinding ties an authentication exchange to the TLS session it runs
// in, so that it cannot be relayed over another one.
type ChannelBinding struct {
	// Type is the registered name of the binding, such as
	// "tls-server-end-point".
	Type string
	// Data is the binding's bytes.
	Data []byte
}

// TLSServerEndPoint returns the tls-server-end-point binding of a session (RFC
// 5929 section 4): a hash of the server's certificate. It reports false when
// there is no certificate, or its signature algorithm has no single hash, for
// which the binding is not defined. It is what [Select] uses.
func TLSServerEndPoint(state *tls.ConnectionState) (ChannelBinding, bool) {
	if state == nil || len(state.PeerCertificates) == 0 {
		return ChannelBinding{}, false
	}
	cert := state.PeerCertificates[0]
	var h crypto.Hash
	switch cert.SignatureAlgorithm {
	case x509.MD5WithRSA, x509.SHA1WithRSA, x509.DSAWithSHA1, x509.ECDSAWithSHA1,
		x509.SHA256WithRSA, x509.SHA256WithRSAPSS, x509.DSAWithSHA256, x509.ECDSAWithSHA256:
		h = crypto.SHA256 // MD5 and SHA-1 are replaced by SHA-256
	case x509.SHA384WithRSA, x509.SHA384WithRSAPSS, x509.ECDSAWithSHA384:
		h = crypto.SHA384
	case x509.SHA512WithRSA, x509.SHA512WithRSAPSS, x509.ECDSAWithSHA512:
		h = crypto.SHA512
	default:
		return ChannelBinding{}, false
	}
	d := h.New()
	d.Write(cert.Raw)
	return ChannelBinding{Type: "tls-server-end-point", Data: d.Sum(nil)}, true
}

// TLSExporter returns the tls-exporter binding of a session (RFC 9266). It
// reports false when the session cannot export keying material, as a TLS 1.2
// session without the extended master secret cannot. Use it only with a server
// that supports it; pass it to [WithChannelBinding].
func TLSExporter(state *tls.ConnectionState) (ChannelBinding, bool) {
	if state == nil || !state.HandshakeComplete {
		return ChannelBinding{}, false
	}
	data, err := state.ExportKeyingMaterial("EXPORTER-Channel-Binding", nil, 32)
	if err != nil {
		return ChannelBinding{}, false
	}
	return ChannelBinding{Type: "tls-exporter", Data: data}, true
}
