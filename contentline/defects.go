package contentline

import "recursiveai.org/go/onemail/item"

// Family is the defect family of this package.
const Family item.Family = "contentline"

// Defects of lines and component structure. Offsets are byte positions in the
// input.
const (
	DefectByteOrderMark                 item.Code = "byte-order-mark"
	DefectBareLineFeed                  item.Code = "bare-line-feed"
	DefectBareCarriageReturn            item.Code = "bare-carriage-return"
	DefectAmbiguousDoubleCarriageReturn item.Code = "ambiguous-double-carriage-return"
	DefectOrphanContinuation            item.Code = "orphan-continuation"
	DefectMissingColon                  item.Code = "missing-colon"
	DefectEmptyName                     item.Code = "empty-name"
	DefectInvalidNameCharacter          item.Code = "invalid-name-character"
	DefectEmptyParameterName            item.Code = "empty-parameter-name"
	DefectUnterminatedQuote             item.Code = "unterminated-quote"
	DefectWhitespaceAroundDelimiter     item.Code = "whitespace-around-delimiter"
	DefectAmbiguousCaretEncoding        item.Code = "ambiguous-caret-encoding"
	DefectQuotedPrintableSoftBreak      item.Code = "quoted-printable-soft-break"
	DefectBase64ContinuationWithoutFold item.Code = "base64-continuation-without-fold"
	DefectBeginWithoutName              item.Code = "begin-without-name"
	DefectMissingEnd                    item.Code = "missing-end"
	DefectUnmatchedEnd                  item.Code = "unmatched-end"
)

// Defects of text encodings.
const (
	DefectAmbiguousNonUTF8Text item.Code = "ambiguous-non-utf8-text"
	DefectUnknownCharset       item.Code = "unknown-charset"
)

// Defects that report a limit of [Limits].
const (
	DefectLineTooLong            item.Code = "line-too-long"
	DefectDepthLimitExceeded     item.Code = "depth-limit-exceeded"
	DefectComponentLimitExceeded item.Code = "component-limit-exceeded"
	DefectPropertyLimitExceeded  item.Code = "property-limit-exceeded"
	DefectTotalSizeLimitExceeded item.Code = "total-size-limit-exceeded"
)

// maxDefects bounds the defects kept for one input.
const maxDefects = 1000

type defectList struct {
	list []item.Defect
	once map[item.Code]bool
	full bool
}

func (d *defectList) add(code item.Code, offset int) {
	if d == nil || d.full {
		return
	}
	if len(d.list) >= maxDefects {
		d.full = true
		d.list = append(d.list, item.Defect{Family: Family, Code: item.DefectLimitExceeded, Offset: -1})
		return
	}
	d.list = append(d.list, item.Defect{Family: Family, Code: code, Offset: int64(offset)})
}

// addOnce records a defect that describes the file rather than one line.
func (d *defectList) addOnce(code item.Code, offset int) {
	if d == nil || d.once[code] {
		return
	}
	if d.once == nil {
		d.once = map[item.Code]bool{}
	}
	d.once[code] = true
	d.add(code, offset)
}
