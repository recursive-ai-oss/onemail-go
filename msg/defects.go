package msg

import (
	"recursiveai.org/go/onemail/internal/formaterr"

	"recursiveai.org/go/onemail/item"
)

// The defects of reading a message file, in the family [mapi.Family]. A reader
// also reports the model's own, such as duplicate properties and code pages.
const (
	// DefectNotCompoundFile: the input has no compound file signature.
	DefectNotCompoundFile item.Code = "not-a-compound-file"
	// DefectCompoundFileInvalid: the container breaks MS-CFB. Such a file is
	// refused unless [WithRecovery] is given.
	DefectCompoundFileInvalid item.Code = "compound-file-invalid"
	// DefectNotMessage: a compound file without a message's property stream.
	DefectNotMessage item.Code = "not-a-message"
	// DefectLimitReached: a limit of [Limits] left something out.
	DefectLimitReached item.Code = "limit-reached"
	// DefectPropertyStreamMissing: an object has no property stream.
	DefectPropertyStreamMissing item.Code = "property-stream-missing"
	// DefectPropertyStreamTruncated: a property stream ends within its header
	// or within an entry.
	DefectPropertyStreamTruncated item.Code = "property-stream-truncated"
	// DefectUnknownPropertyType: a type MS-OXCDATA does not define.
	DefectUnknownPropertyType item.Code = "unknown-property-type"
	// DefectValueStreamMissing: an entry's value stream is not there; the value
	// is empty.
	DefectValueStreamMissing item.Code = "value-stream-missing"
	// DefectValueSizeMismatch: an entry's size is not that of its stream; the
	// stream is the value.
	DefectValueSizeMismatch item.Code = "value-size-mismatch"
	// DefectOddStringLength: a UTF-16 string of an odd number of bytes.
	DefectOddStringLength item.Code = "odd-string-length"
	// DefectMultiValueTrailingBytes: a multi-valued stream that is not a whole
	// number of elements.
	DefectMultiValueTrailingBytes item.Code = "multi-value-trailing-bytes"
	// DefectMultiValueLengthMismatch: the element streams do not agree with the
	// length stream.
	DefectMultiValueLengthMismatch item.Code = "multi-value-length-mismatch"
	// DefectMultiValueStreamMissing: an element stream is not there; the
	// element is empty.
	DefectMultiValueStreamMissing item.Code = "multi-value-stream-missing"
	// DefectAmbiguousOrphanValueStream: a value stream without an entry, read
	// as a property.
	DefectAmbiguousOrphanValueStream item.Code = "ambiguous-orphan-value-stream"
	// DefectUnreferencedStream: a stream or storage that is no part of the
	// message; it is ignored.
	DefectUnreferencedStream item.Code = "unreferenced-stream"
	// DefectAmbiguousStringType: a string of the other kind than the store
	// support mask states; the property's own type decides.
	DefectAmbiguousStringType item.Code = "ambiguous-string-type"
	// DefectNamedEntryStreamInvalid: the named property entry stream is not
	// whole entries.
	DefectNamedEntryStreamInvalid item.Code = "named-property-entry-stream-invalid"
	// DefectNamedGUIDStreamInvalid: the GUID stream is not whole GUIDs.
	DefectNamedGUIDStreamInvalid item.Code = "named-property-guid-stream-invalid"
	// DefectNamedReferenceInvalid: a named property entry points outside the
	// GUID or string stream.
	DefectNamedReferenceInvalid item.Code = "named-property-reference-invalid"
	// DefectNamedUnmapped: a property in the named range without a name.
	DefectNamedUnmapped item.Code = "named-property-unmapped"
	// DefectNamedIndexMismatch: an entry states another index than its
	// position; the position counts.
	DefectNamedIndexMismatch item.Code = "named-property-index-mismatch"
	// DefectNestedNamedMap: an embedded message has its own name map; the
	// file's top-level one is used.
	DefectNestedNamedMap item.Code = "nested-named-property-map"
	// DefectRecipientCountMismatch: the header states another number of
	// recipients than there are; those found count.
	DefectRecipientCountMismatch item.Code = "recipient-count-mismatch"
	// DefectAttachmentCountMismatch is the same for attachments.
	DefectAttachmentCountMismatch item.Code = "attachment-count-mismatch"
	// DefectStorageNameInvalid: a recipient or attachment storage whose number
	// is not eight hexadecimal digits; it is ignored.
	DefectStorageNameInvalid item.Code = "storage-name-invalid"
	// DefectEmbeddedObjectMissing: an attachment says it holds a message and
	// has none.
	DefectEmbeddedObjectMissing item.Code = "embedded-object-missing"
	// DefectEmbeddedObjectNotStorage: the embedded message is a stream; its
	// bytes are the property's value.
	DefectEmbeddedObjectNotStorage item.Code = "embedded-object-not-storage"
	// DefectEmbeddingTooDeep: a message nested beyond [Limits.MaxDepth], kept
	// as a storage.
	DefectEmbeddingTooDeep item.Code = "embedding-too-deep"
	// DefectCompoundFileRecovered: the container was damaged and recovery ran.
	DefectCompoundFileRecovered item.Code = "compound-file-recovered"
	// DefectCompoundFileDamage: one repair made by recovery. Offset is a
	// position in the file.
	DefectCompoundFileDamage item.Code = "compound-file-damage"
	// DefectRecoverySearchCut: the search for a lost directory stopped at the
	// bound of [WithRecovery], so content beyond it was not looked for. Offset
	// is where in the file it stopped.
	DefectRecoverySearchCut item.Code = "recovery-search-cut"
	// DefectStreamDamaged: a stream cut short by damage. File is the stream's
	// name and Offset the number of bytes kept.
	DefectStreamDamaged item.Code = "stream-damaged"
)

// ErrFormat is matched by errors.Is for input that is not a readable message
// file. The error is a [*FormatError] that says why.
var ErrFormat = formaterr.New("msg: not an Outlook message file")

// FormatError reports why nothing could be read.
type FormatError struct {
	// Code is [DefectNotCompoundFile], [DefectCompoundFileInvalid] or
	// [DefectNotMessage].
	Code item.Code
	// Err is the container's error, or nil.
	Err error
}

// Error returns the reason.
func (e *FormatError) Error() string {
	s := ErrFormat.Error() + ": " + string(e.Code)
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap returns [ErrFormat] and the container's error.
func (e *FormatError) Unwrap() []error {
	if e.Err == nil {
		return []error{ErrFormat}
	}
	return []error{ErrFormat, e.Err}
}
