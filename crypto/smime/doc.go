// Package smime signs, encrypts, verifies and decrypts mail with S/MIME 4.0
// (RFC 8551, RFC 8550, RFC 1847, RFC 5652, RFC 5083), and opens Outlook's
// S/MIME items (MS-OXOSMIME).
//
// The package does the mail side: which bytes are signed, how the message is
// framed and what lies outside the protection. The CMS structures and all
// cryptography are those of recursiveai.org/go/onecrypto. No certificate or key
// store of the operating system is read, and nothing is trusted unless the
// caller names it.
//
// # Reading a result
//
// Three questions have three answers, and a program that shows mail as coming
// from somebody needs all of them:
//
//   - is the signature sound: was it made, over exactly these bytes, by the
//     holder of the certificate's key ([SignerResult.SignatureValid]);
//   - is the certificate trusted: does it chain to an anchor given with
//     [WithRoots] ([SignerResult.Trusted], [Result.SignersTrusted]);
//   - is the signer the sender: does the certificate name the address in From
//     ([SignerResult.SenderMatch]).
//
// Nothing is fetched, so revocation is checked only by the data the caller
// gives ([WithCRLs], [WithOCSPResponses]) and the message carries. A
// certificate known to be revoked is never trusted. One of unknown status is,
// unless [WithRevocation] requires it to be known: see
// [SignerResult.Revocation] and [StatusRevocationUnknown].
//
// Anyone can sign with a self-made certificate that names any address, so a
// sound signature alone says nothing about who sent a message. [Result.Verify]
// asks all of these at once, and also that nothing was added around what is
// signed. Use it unless you have a reason to judge the parts yourself.
//
// Only [Result.Content] is covered by what was checked. Parts beside a signed
// or encrypted part, and the headers of the message, are listed in
// [Result.Outside] and are never part of the content. When a signature does not
// hold, Content is nil and what was found is in [Result.Unverified].
//
// Encryption with AES-CBC, which most mail uses, does not show that content was
// not altered: such layers carry [DefectUnauthenticatedEncryption]. Do not let
// displayed content load anything from the network, do not join decrypted text
// to the text around it, and do not let a sender learn whether a message failed
// to decrypt (see [WithDecryptionKeys]).
package smime
