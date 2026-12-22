package eml

import "recursiveai.org/go/onemail/item"

// Family is the defect family of everything this package reports.
const Family item.Family = "mime"

// Structure and header block.
const (
	DefectMissingHeaderBodySeparator         item.Code = "missing-header-body-separator"
	DefectHeaderContinuationWithoutHeader    item.Code = "header-continuation-without-header"
	DefectBareCarriageReturnInHeader         item.Code = "bare-carriage-return-in-header"
	DefectNULInHeader                        item.Code = "nul-in-header"
	DefectControlCharacterInHeader           item.Code = "control-character-in-header"
	DefectUTF8Header                         item.Code = "utf8-header" // informational: valid RFC 6532
	DefectAmbiguousEightBitHeader            item.Code = "ambiguous-eight-bit-header"
	DefectInvalidHeaderName                  item.Code = "invalid-header-name"
	DefectWhitespaceBeforeHeaderColon        item.Code = "whitespace-before-header-colon"
	DefectMixedLineEndings                   item.Code = "mixed-line-endings"
	DefectAmbiguousDuplicateContentType      item.Code = "ambiguous-duplicate-content-type"
	DefectAmbiguousDuplicateTransferEncoding item.Code = "ambiguous-duplicate-transfer-encoding"
	DefectInvalidContentType                 item.Code = "invalid-content-type"
	DefectUnknownTransferEncoding            item.Code = "unknown-transfer-encoding"
)

// Multipart.
const (
	DefectMultipartWithoutBoundary   item.Code = "multipart-without-boundary"
	DefectEmptyBoundary              item.Code = "empty-boundary"
	DefectBoundaryTooLong            item.Code = "boundary-too-long"
	DefectBoundaryHasTrailingSpace   item.Code = "boundary-has-trailing-space"
	DefectAmbiguousDuplicateBoundary item.Code = "ambiguous-duplicate-boundary"
	DefectAmbiguousBoundaryLikeLine  item.Code = "ambiguous-boundary-like-line"
	DefectAmbiguousEncodedComposite  item.Code = "ambiguous-encoded-composite"
	DefectMissingStartBoundary       item.Code = "missing-start-boundary"
	DefectMissingFinalBoundary       item.Code = "missing-final-boundary"
	DefectEpilogueHasDelimiter       item.Code = "epilogue-has-delimiter"
)

// Text: charsets, encoded words and parameters.
const (
	DefectInvalidCharsetBytes                item.Code = "invalid-charset-bytes"
	DefectAmbiguousUnknownCharset            item.Code = "ambiguous-unknown-charset"
	DefectMalformedEncodedWord               item.Code = "malformed-encoded-word"
	DefectInvalidEncodedWordBase64           item.Code = "invalid-encoded-word-base64"
	DefectInvalidEncodedWordQuotedPrintable  item.Code = "invalid-encoded-word-quoted-printable"
	DefectEncodedWordTooLong                 item.Code = "encoded-word-too-long"
	DefectAmbiguousEncodedWordInQuotedString item.Code = "ambiguous-encoded-word-in-quoted-string"
	DefectAmbiguousSplitMultibyte            item.Code = "ambiguous-split-multibyte"
	DefectInvalidParameter                   item.Code = "invalid-parameter"
	DefectInvalidParameterEscape             item.Code = "invalid-parameter-escape"
	DefectMalformedExtendedParameter         item.Code = "malformed-extended-parameter"
	DefectAmbiguousParameterSegments         item.Code = "ambiguous-parameter-segments"
	DefectDuplicateParameterSegment          item.Code = "duplicate-parameter-segment"
	DefectAmbiguousParameterForms            item.Code = "ambiguous-parameter-forms"
	DefectDuplicateParameter                 item.Code = "duplicate-parameter"
	DefectTextLimitExceeded                  item.Code = "text-limit-exceeded"
)

// Addresses.
const (
	DefectAmbiguousUnquotedCommaInPhrase item.Code = "ambiguous-unquoted-comma-in-phrase"
	DefectMissingAngleBrackets           item.Code = "missing-angle-brackets"
	DefectObsoleteRoute                  item.Code = "obsolete-route"
	DefectEmptyAddress                   item.Code = "empty-address"
	DefectMissingDomain                  item.Code = "missing-domain"
	DefectUnclosedAngle                  item.Code = "unclosed-angle"
	DefectUnterminatedQuote              item.Code = "unterminated-quote"
	DefectAmbiguousAdjacentAngleAddrs    item.Code = "ambiguous-adjacent-angle-addrs"
	DefectUnparsedAddressText            item.Code = "unparsed-address-text"
	DefectObsoleteLocalPart              item.Code = "obsolete-local-part"
	DefectInvalidAddressSyntax           item.Code = "invalid-address-syntax"
)

// Dates and identifiers.
const (
	DefectWeekdayMismatch       item.Code = "weekday-mismatch"
	DefectAmbiguousTwoDigitYear item.Code = "ambiguous-two-digit-year"
	DefectThreeDigitYear        item.Code = "three-digit-year"
	DefectUnknownTimeZone       item.Code = "unknown-time-zone"
	DefectInvalidTimeZone       item.Code = "invalid-time-zone"
	DefectLeapSecond            item.Code = "leap-second"
	DefectFractionalSeconds     item.Code = "fractional-seconds"
	DefectInvalidDate           item.Code = "invalid-date"
	DefectInvalidMessageID      item.Code = "invalid-message-id"
)

// Limits.
const (
	DefectDepthLimitExceeded       item.Code = "depth-limit-exceeded"
	DefectEntityLimitExceeded      item.Code = "entity-limit-exceeded"
	DefectHeaderLimitExceeded      item.Code = "header-limit-exceeded" // block size or field count
	DefectHeaderFieldLimitExceeded item.Code = "header-field-limit-exceeded"
	DefectTotalSizeLimitExceeded   item.Code = "total-size-limit-exceeded"
	// DefectDefectLimitExceeded says that further defects were not recorded.
	DefectDefectLimitExceeded item.Code = "defect-limit-exceeded"
)

// Transfer decoding, reported by [Decoder] and [Entity.Decode].
const (
	DefectInvalidBase64Character         item.Code = "invalid-base64-character"
	DefectMisplacedBase64Padding         item.Code = "misplaced-base64-padding"
	DefectTruncatedBase64Group           item.Code = "truncated-base64-group"
	DefectInvalidQuotedPrintableEscape   item.Code = "invalid-quoted-printable-escape"
	DefectTruncatedQuotedPrintableEscape item.Code = "truncated-quoted-printable-escape"
)
