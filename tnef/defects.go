package tnef

import "recursiveai.org/go/onemail/item"

// Family is the defect family of everything this package reports.
const Family item.Family = "tnef"

// The defects. A defect's offset is the position in the input of the attribute
// concerned, also for one inside an embedded message, or -1. A list cut at
// Limits.MaxDefects ends with [item.DefectLimitExceeded].
const (
	// DefectTruncatedAttribute: the stream ends inside an attribute. What is
	// there of its data is kept.
	DefectTruncatedAttribute item.Code = "attribute-truncated"
	// DefectTrailingBytes: bytes after the last attribute are too few to be
	// another one.
	DefectTrailingBytes item.Code = "trailing-bytes"
	// DefectInvalidLevel: an attribute is at neither the message nor the
	// attachment level. It is not used.
	DefectInvalidLevel item.Code = "invalid-level"
	// DefectChecksumMismatch: an attribute's data does not add up to its
	// checksum. The data is used.
	DefectChecksumMismatch item.Code = "checksum-mismatch"
	// DefectLimitReached: a limit stopped part of the stream from being read.
	DefectLimitReached item.Code = "limit-reached"
	// DefectUnexpectedVersion: the stream does not start with attTnefVersion
	// 0x00010000.
	DefectUnexpectedVersion item.Code = "unexpected-version"
	// DefectMissingCodePage: attOemCodepage is absent or zero.
	DefectMissingCodePage item.Code = "missing-code-page"
	// DefectUnsupportedCodePage: there is no table for the code page, so 1252
	// is used.
	DefectUnsupportedCodePage item.Code = "unsupported-code-page"
	// DefectMalformedAttribute: an attribute's data does not have the form of
	// its ID. It is not turned into properties.
	DefectMalformedAttribute item.Code = "attribute-malformed"
	// DefectUnknownAttribute: the attribute ID is not one MS-OXTNEF defines.
	DefectUnknownAttribute item.Code = "unknown-attribute"
	// DefectNoRendData: attachment attributes come before any
	// attAttachRendData. They still make an attachment.
	DefectNoRendData item.Code = "attachment-without-rend-data"
	// DefectInvalidDate: a date names no moment.
	DefectInvalidDate item.Code = "invalid-date"
	// DefectTruncatedProperties: a property list ends before the properties it
	// announces.
	DefectTruncatedProperties item.Code = "property-list-truncated"
	// DefectUnknownPropertyType: a property has a type whose size is unknown,
	// so the rest of its list cannot be read.
	DefectUnknownPropertyType item.Code = "unknown-property-type"
	// DefectInvalidPropertyName: a named property's name is neither a number
	// nor a string. The rest of its list is not read.
	DefectInvalidPropertyName item.Code = "invalid-named-property"
	// DefectUnterminatedString: a string value has no terminator.
	DefectUnterminatedString item.Code = "string-not-terminated"
	// DefectValueCount: a single-valued property states another number of
	// values than one. The first is used.
	DefectValueCount item.Code = "value-count-mismatch"
	// DefectInvalidEmbedded: an embedded message is not a TNEF stream. Its
	// bytes stay in the property.
	DefectInvalidEmbedded item.Code = "embedded-message-invalid"
	// DefectEmbeddingTooDeep: an embedded message is nested beyond
	// Limits.MaxDepth. Its bytes stay in the property.
	DefectEmbeddingTooDeep item.Code = "embedding-too-deep"
	// DefectRTFTooLarge: compressed RTF announces more than
	// Limits.MaxRTFBytes. It is kept compressed, as stored.
	DefectRTFTooLarge item.Code = "rtf-exceeds-limit"

	// DefectAmbiguousDuplicateAttribute: an attribute appears twice; the last
	// one is used.
	DefectAmbiguousDuplicateAttribute item.Code = "ambiguous-duplicate-attribute"
	// DefectAmbiguousLegacyConflict: an attribute and the encapsulated
	// property it stands for differ; the property is used (MS-OXTNEF section
	// 2.1.3).
	DefectAmbiguousLegacyConflict item.Code = "ambiguous-legacy-conflict"
	// DefectAmbiguousMessageClass: a message class of the old form, such as
	// "IPM.Microsoft Mail.Note", is read as the present one (MS-OXTNEF section
	// 2.3.3.4).
	DefectAmbiguousMessageClass item.Code = "ambiguous-message-class"
	// DefectAmbiguousClassChecksum: a message class has a wrong checksum,
	// which old writers produce. It is used.
	DefectAmbiguousClassChecksum item.Code = "ambiguous-message-class-checksum"
	// DefectAmbiguousAttachData: an embedded or OLE attachment also has
	// attAttachData, which is not used (MS-OXTNEF section 2.3.3.7).
	DefectAmbiguousAttachData item.Code = "ambiguous-attach-data-ignored"
	// DefectAmbiguousCodePage: attOemCodepage and PidTagMessageCodepage
	// differ; attOemCodepage decides (MS-OXTNEF section 2.3.3.2).
	DefectAmbiguousCodePage item.Code = "ambiguous-code-page"
	// DefectAmbiguousOwner: attOwner in a message that is not about a meeting
	// is read as the sent-representing address.
	DefectAmbiguousOwner item.Code = "ambiguous-owner"
)

type defects struct {
	list    []item.Defect
	max     int
	dropped int
}

func (d *defects) add(code item.Code, offset int64) {
	if len(d.list) >= d.max {
		d.dropped++
		return
	}
	d.list = append(d.list, item.Defect{Family: Family, Code: code, Offset: offset})
}

func (d *defects) all() []item.Defect {
	out := append([]item.Defect(nil), d.list...)
	if d.dropped > 0 {
		out = append(out, item.Defect{Family: Family, Code: item.DefectLimitExceeded, Offset: -1})
	}
	return out
}
