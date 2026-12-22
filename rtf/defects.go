package rtf

import (
	"recursiveai.org/go/onemail/internal/formaterr"

	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of everything this package reports.
const Family item.Family = "rtf"

// ErrFormat reports input that is not the format asked for: not an RTF
// document, or not a compressed RTF stream.
var ErrFormat = formaterr.New("rtf: not in the expected format")

// The defects of compressed RTF. A list cut at Limits.MaxDefects ends with
// [item.DefectLimitExceeded].
const (
	// DefectHeaderTruncated: fewer than the 16 bytes of the header.
	DefectHeaderTruncated item.Code = "header-truncated"
	// DefectUnknownCompressionType: neither LZFu nor MELA.
	DefectUnknownCompressionType item.Code = "unknown-compression-type"
	// DefectCompressedSizeMismatch: the header states another size than the
	// input has. The stated range is read when the input holds it.
	DefectCompressedSizeMismatch item.Code = "compressed-size-mismatch"
	// DefectMissingEndMarker: the data ends before its end marker.
	DefectMissingEndMarker item.Code = "missing-end-marker"
	// DefectCRCMismatch: the checksum differs. The data is decoded anyway.
	DefectCRCMismatch item.Code = "crc-mismatch"
	// DefectRawSizeMismatch: the data holds another number of bytes than the
	// header states. The data wins.
	DefectRawSizeMismatch item.Code = "raw-size-mismatch"
	// DefectReferenceBeyondDictionary: a reference to a part of the
	// dictionary nothing was written to. It reads as zero bytes.
	DefectReferenceBeyondDictionary item.Code = "reference-beyond-dictionary"
	// DefectOutputLimitExceeded: more than Limits.MaxDecompressedBytes.
	DefectOutputLimitExceeded item.Code = "output-limit-exceeded"
	// DefectExpansionRatioExceeded: the header states more than
	// Limits.MaxExpansionRatio times the input.
	DefectExpansionRatioExceeded item.Code = "expansion-ratio-exceeded"
)

// The defects of the token layer.
const (
	// DefectUnbalancedGroupEnd: a closing brace with no group to close.
	DefectUnbalancedGroupEnd item.Code = "unbalanced-group-end"
	// DefectUnclosedGroups: the document ends inside a group.
	DefectUnclosedGroups item.Code = "unclosed-groups"
	// DefectNestingLimitExceeded: groups deeper than Limits.MaxGroupDepth.
	// Reading stops there.
	DefectNestingLimitExceeded item.Code = "nesting-limit-exceeded"
	// DefectParameterOverflow: a parameter outside 32 bits. It is clamped.
	DefectParameterOverflow item.Code = "parameter-overflow"
	// DefectInvalidHexEscape: \' not followed by two hex digits.
	DefectInvalidHexEscape item.Code = "invalid-hex-escape"
	// DefectBinaryDataTruncated: \binN states more bytes than follow.
	DefectBinaryDataTruncated item.Code = "binary-data-truncated"
	// DefectTruncatedToken: the document ends inside a token.
	DefectTruncatedToken item.Code = "truncated-token"
)

// The defects of de-encapsulation and conversion.
const (
	// DefectNotRTF: the input does not start with "{\rtf".
	DefectNotRTF item.Code = "not-rtf"
	// DefectNotEncapsulated: the document wraps neither HTML nor text.
	DefectNotEncapsulated item.Code = "not-encapsulated"
	// DefectLoneSurrogate: half a surrogate pair; it reads as U+FFFD.
	DefectLoneSurrogate item.Code = "lone-surrogate"
	// DefectAmbiguousUnknownCodePage: a code page with no decoder; the
	// document's own code page is used instead.
	DefectAmbiguousUnknownCodePage item.Code = "ambiguous-unknown-code-page"
	// DefectAmbiguousHTMLRTFInPlainText: \htmlrtf in wrapped plain text,
	// where it has no meaning. It is ignored.
	DefectAmbiguousHTMLRTFInPlainText item.Code = "ambiguous-html-rtf-in-plain-text"
	// DefectContentLimitExceeded: more than Limits.MaxNodes or
	// Limits.MaxTextBytes. The rest of the document is dropped.
	DefectContentLimitExceeded item.Code = "content-limit-exceeded"
	// DefectInvalidPictureData: a picture of no known format. It is left out.
	DefectInvalidPictureData item.Code = "invalid-picture-data"
	// DefectPictureLimitExceeded: a picture over Limits.MaxPictureBytes, or
	// past Limits.MaxTotalPictureBytes. It is left out.
	DefectPictureLimitExceeded item.Code = "picture-limit-exceeded"
	// DefectAmbiguousPictureFormat: the picture's bytes are of another format
	// than it declares. The bytes win.
	DefectAmbiguousPictureFormat item.Code = "ambiguous-picture-format"
	// DefectUndefinedReference: a list or colour number with no definition.
	DefectUndefinedReference item.Code = "undefined-reference"
	// DefectNestedTableFlattened: a table inside a cell; its text joins the cell.
	DefectNestedTableFlattened item.Code = "nested-table-flattened"
	// DefectAmbiguousListLevel: a list level deeper than the list defines.
	DefectAmbiguousListLevel item.Code = "ambiguous-list-level"
	// DefectAmbiguousSymbolFont: text in a symbol font, kept as private-use
	// code points.
	DefectAmbiguousSymbolFont item.Code = "ambiguous-symbol-font"
	// DefectAmbiguousBareCell: a cell end outside any table row.
	DefectAmbiguousBareCell item.Code = "ambiguous-bare-cell"
	// DefectUnsafeLink: a link whose scheme could run code or reach local
	// files. Its text is kept and the link dropped.
	DefectUnsafeLink item.Code = "unsafe-link"
)

type defects struct {
	list []item.Defect
	max  int // 0 or less: no limit
	full bool
}

// merge adds the defects of a tokenizer, keeping the mark of a cut list.
func (d *defects) merge(list []item.Defect) {
	for _, x := range list {
		if x.Code == item.DefectLimitExceeded {
			if !d.full {
				d.list, d.full = append(d.list, x), true
			}
			return
		}
		d.add(x.Code, int(x.Offset))
	}
}

func (d *defects) add(code item.Code, offset int) {
	if d.full {
		return
	}
	if d.max > 0 && len(d.list) >= d.max {
		code, offset, d.full = item.DefectLimitExceeded, -1, true
	}
	d.list = append(d.list, item.Defect{Family: Family, Code: code, Offset: int64(offset)})
}
