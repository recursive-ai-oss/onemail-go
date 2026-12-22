// Package rtf reads and writes the Rich Text Format that mail carries: the
// compressed form Outlook stores (MS-OXRTFCP), the HTML and plain text Outlook
// wraps inside RTF (MS-OXRTFEX), the token layer beneath both, and the
// conversion of documents written as RTF to HTML and plain text.
//
// Every function accepts any bytes. Damage is reported as [item.Defect] values
// of [Family], with byte offsets into the input, and never panics; work and
// memory are bounded by [Limits].
//
//	packed := rtf.Compress(document)
//	plain, err := rtf.Decompress(packed)
//	body, err := rtf.Deencapsulate(plain.Data) // the HTML or text Outlook wrapped
//	if body.Kind == rtf.KindNone {
//		page, err := rtf.ToHTML(plain.Data) // the document was written as RTF
//	}
package rtf
