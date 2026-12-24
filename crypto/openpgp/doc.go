// Package openpgp signs, encrypts, verifies and decrypts mail with OpenPGP:
// PGP/MIME (RFC 3156), inline OpenPGP in text bodies (RFC 9580 sections 6 and
// 7), protected headers (RFC 9788 and the drafts before it), Autocrypt headers
// and the choice of recipient keys.
//
// The package does the mail side: which bytes are signed, how the message is
// framed and what lies outside the protection. Keys, packets and all
// cryptography are those of recursiveai.org/go/onecrypto/openpgp. No keyring
// is read and nothing is trusted unless the caller names it.
//
// # Reading a result
//
// Three questions have three answers:
//
//   - is the signature sound: was it made over exactly these bytes by a usable
//     key of a certificate given with [WithCertificates]
//     ([SignerResult.Status], [Result.Authenticated]);
//   - which certificate made it, which is the caller's trust decision: a
//     certificate is believed because the caller supplied it, never because a
//     message carries it;
//   - is the signer the sender: does a user ID that the key certified itself
//     name the address in From ([SignerResult.SenderMatch]).
//
// [Result.Verify] asks all of these at once, and also that nothing was added
// around what is signed. Use it unless you have a reason to judge the parts
// yourself. Encryption alone authenticates nobody.
//
// Only [Result.Content] is covered by what was checked. Parts beside a signed
// or encrypted part, text around an inline block and the headers of the
// message are never part of the content. When a signature does not hold,
// or could not be checked, Content is nil and what was found is in
// [Result.Unverified]. An armored
// block quoted or repeated inside protected content is text, not another
// layer.
//
// # Limits
//
// What a limit stops has [StatusLimitExceeded] or an error matching
// [onecrypto.ErrLimit]; it is not thereby wrong, revoked or unknown. With
// several signatures, one that is not judged is marked by
// [SignerResult.Unchecked], and the layer is not OK though another holds.
// Compressed content is bounded in proportion to the message, see
// [Limits.MaxDecompressionRatio].
//
// Do not let displayed content load anything from the network, do not join
// decrypted text to the text around it, and do not let a sender learn whether
// a message failed to decrypt.
package openpgp
