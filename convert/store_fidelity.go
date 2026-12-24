package convert

import (
	"slices"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/tnef"
)

// SourceFamily is a kind of source item, for [Fidelity].
type SourceFamily string

// The families.
const (
	SourceMIME            SourceFamily = "mime" // mail from any mail store or message file
	SourceOutlookMail     SourceFamily = "outlook-mail"
	SourceOutlookCalendar SourceFamily = "outlook-calendar"
	SourceOutlookContact  SourceFamily = "outlook-contact"
	SourceOLMMail         SourceFamily = "olm-mail"
	SourceOLMCalendar     SourceFamily = "olm-calendar"
	SourceOLMContact      SourceFamily = "olm-contact"
	SourceOLMOther        SourceFamily = "olm-other"
	SourceCalendarFile    SourceFamily = "calendar-file"
	SourceCardFile        SourceFamily = "card-file"
)

// FidelityLevel is how well a part of an item survives a conversion.
type FidelityLevel uint8

// The levels.
const (
	// Carried unchanged: the same bytes, or the same values.
	FidelityExact FidelityLevel = iota + 1
	// Carried in the target's own form, by a rule that reading it back undoes.
	FidelityDerived
	// Carried in a weaker form, each case in the loss report.
	FidelityApproximated
	// Not carried: in the loss report, or the item is skipped.
	FidelityLost
	// The source has nothing of this kind.
	FidelityNone
)

var fidelityNames = [...]string{"unknown", "exact", "derived", "approximated", "lost", "none"}

// String returns a lower-case name such as "derived".
func (l FidelityLevel) String() string {
	if int(l) < len(fidelityNames) {
		return fidelityNames[l]
	}
	return fidelityNames[0]
}

// FidelityCell says what survives when items of one family are written to one
// target by [Store].
type FidelityCell struct {
	Source SourceFamily
	Target item.Format
	// Content is headers, addresses, bodies and attachments, or an
	// appointment's or contact's fields; Properties what only the source's own
	// format holds; Flags the read and reply state and keywords; Folders the
	// folder an item is in.
	Content, Properties, Flags, Folders FidelityLevel
	// Codes are the codes that the losses of such a conversion may have, apart
	// from bookkeeping.
	Codes []item.Code
	// Skip is why such items are not written, "" when they are.
	Skip SkipReason
	Note string
}

// FidelityMatrix returns a cell for every source family and target.
func FidelityMatrix() []FidelityCell {
	var out []FidelityCell
	for _, s := range []SourceFamily{SourceMIME, SourceOutlookMail, SourceOutlookCalendar, SourceOutlookContact,
		SourceOLMMail, SourceOLMCalendar, SourceOLMContact, SourceOLMOther, SourceCalendarFile, SourceCardFile} {
		for _, t := range targets {
			cell, _ := Fidelity(s, t)
			out = append(out, cell)
		}
	}
	return out
}

// The codes of the item conversions.
var (
	codesFromMIME = []item.Code{CodeDateZoneNotStored, CodeEmbeddedMessageTooDeep, CodeExtraAuthorsNotMapped,
		CodeGroupFlattened, CodeInReplyToFirstOnly, CodeLimitExceeded, CodePartHeaderNotMapped, CodePartsTooDeep,
		CodeRepeatedHeaderNotMapped, CodeThreadIndexNotBase64, CodeTNEFNotUsed, CodeTNEFMessageClassUsed,
		CodeTNEFPartUnpacked, CodeTNEFPropertyIgnored, CodeTNEFRecipientIgnored, CodeTNEFTrailingCRLFIgnored}
	codesToMIME = []item.Code{CodeAttachmentByReference, CodeAttachmentWithoutData, CodeBodyLineBreaksNormalized,
		CodeCompositeTypeOnFlatData, CodeEmbeddedMessageTooDeep, CodeHTMLFromRTF, CodeInvalidMediaType,
		CodeMessageClassNotCarried, CodeNoInternetMapping, CodeRTFCarriedAsTextRTF, CodeRTFRedundant,
		CodeRTFUndecodable, CodeTextFromRTF, CodeTNEFPlainTextNotRendered, tnef.CodeWriterLimit,
		CodeAddressSpellingFromTransportHeader, CodeAddressUnresolved, CodeBccNotWritten, CodeDateFromDeliveryTime,
		CodeDateSubSecondDropped, CodeDefaultValueNotWritten, CodeExchangeAddressWrittenAsSMTP, CodeKeywordSplit,
		CodeReplyToUnresolved, CodeSubjectPrefixMarkerRemoved, CodeTransportHeaderLineSkipped,
		CodeTransportHeaderOverridden, CodeTransportHeadersRewritten, CodeValueOutOfRange, CodeLimitExceeded}
	codesToICal = []item.Code{CodeAdditionalRecipientsInReply, CodeAllDayZoneNotCarried, CodeAttachmentNotCarried,
		CodeAttendeeWithoutSMTPAddress, CodeForwardNotificationHasNoMethod, CodeMessageClassNotCarried,
		CodeMissingTime, CodeNoICalMapping, CodeOrganizerWithoutSMTPAddress, CodeRTFBodyNotCarried,
		CodeUIDSynthesized, CodeDamagedStructure, CodeLimitExceeded, CodeAmbiguousFirstInstance,
		CodeAmbiguousShortMonth, CodeRecurrenceNotCarried, CodeTaskStatusWeakened, CodeUnsupportedCalendar}
	codesToVCard = []item.Code{CodeAttachmentNotCarried, CodeDefaultValueNotWritten, CodeDerivedProperty,
		CodeEmailSlotChanged, CodeEmptyValueNotWritten, CodeExchangeAddressNotExported, CodeMemberNotCarried,
		CodeMessageClassNotCarried, CodeNotInThisVersion, CodeNoVCardMapping, CodePhoneSlotChanged,
		CodeUnsupportedPhotoType, CodeUserFieldSlotChanged, CodeLimitExceeded}
	codesFromOLM = []item.Code{CodeAllDayEnd, CodeAttendeeStatus, CodeAttendeeWithoutSMTPAddress, CodeDamagedStructure,
		CodeDateOnlyZone, CodeEndZoneIgnored, CodeFloatingTime, CodeMemberName, CodeMemberNotCarried,
		CodeMessageClassNotCarried, CodeMissingTime, CodeOrganizerWithoutSMTPAddress, CodeRecurrenceKind,
		CodeRelativeRecurrence, CodeUIDSynthesized, CodeUnmapped, CodeValueOutOfRange}
	codesMSG = []item.Code{msg.CodeTooManyProperties, msg.CodeTooManyRecipients,
		msg.CodeTooManyAttachments, msg.CodeTooManyNamed, msg.CodeTooManyValues, msg.CodeTooManyEntries,
		msg.CodeValueTooLarge, msg.CodeTotalTooLarge, msg.CodeEmbeddingTooDeep,
		msg.CodeUnsupportedCodePage, msg.CodeDuplicateProperty, msg.CodeEmptyStringDropped,
		msg.CodeStringConverted, msg.CodeStringNotRepresentable, msg.CodePropertyAdjusted,
		msg.CodeNamedUnmapped, msg.CodeFixedValueResized, msg.CodeOddStringLength,
		msg.CodeAttachmentDataDropped, msg.CodeStorageEntryDropped}
	formCodes = []item.Code{cl.LossFolding, cl.LossNameCase, cl.LossItemOrder, cl.LossLineNotCarried, cl.LossRedundantValueParameter, cl.LossDuplicateParameterMerged, cl.LossCharsetRemoved, cl.LossTransferEncodingRemoved, cl.LossBareParameterAsType, cl.LossInlineBinaryAsDataURI, cl.LossValueNotRepresentable, cl.LossStructuredPadded, cl.LossExtraComponentsDropped, cl.LossVersionNotCarried, cl.LossGroupNotCarried, cl.LossComponentNotCarried, cl.LossPropertyNotCarried, cl.LossParameterNotCarried, cl.LossTypeNameNotCarried, cl.LossInvalidXMLCharacter, cl.LossVersionSpecificForm, cl.LossAmbiguousValueType}
	codesPST  = []item.Code{pst.DefectPropertyAdded, pst.DefectPropertyAdjusted, pst.DefectDuplicateProperty,
		pst.DefectNamedPropertyUnmapped, pst.DefectNamedPropertyLimit, pst.DefectUnsupportedType,
		pst.DefectEmbeddingTooDeep, pst.DefectTooManyChildren}
)

// Fidelity says what survives when items of a family are written to a target.
// ok is false for a family or target that does not exist.
func Fidelity(source SourceFamily, to item.Format) (cell FidelityCell, ok bool) {
	if !slices.Contains(targets, to) {
		return cell, false
	}
	cell = FidelityCell{Source: source, Target: to}
	var codes []item.Code
	add := func(lists ...[]item.Code) {
		for _, l := range lists {
			codes = append(codes, l...)
		}
	}
	skip := func(why SkipReason, note string) (FidelityCell, bool) {
		cell.Content, cell.Properties, cell.Flags, cell.Folders = FidelityLost, FidelityLost, FidelityLost, FidelityLost
		cell.Skip, cell.Note = why, note
		return cell, true
	}
	set := func(content, properties, flags, folders FidelityLevel, note string) {
		cell.Content, cell.Properties, cell.Flags, cell.Folders, cell.Note = content, properties, flags, folders, note
	}
	var class itemClass
	switch source {
	case SourceMIME, SourceOutlookMail, SourceOLMMail:
		class = classMessage
	case SourceOutlookCalendar, SourceOLMCalendar, SourceCalendarFile:
		class = classCalendar
	case SourceOutlookContact, SourceOLMContact, SourceCardFile:
		class = classContact
	case SourceOLMOther:
		class = classOther
	default:
		return FidelityCell{}, false
	}
	outlook := source == SourceOutlookMail || source == SourceOutlookCalendar || source == SourceOutlookContact
	olm := source == SourceOLMMail || source == SourceOLMCalendar || source == SourceOLMContact || source == SourceOLMOther
	file := source == SourceCalendarFile || source == SourceCardFile

	switch {
	case class == classOther:
		return skip(SkipNotMail, "categories and the like are not mail")
	case calendarForm(to) && class != classCalendar:
		return skip(SkipNotCalendarItem, "the target holds appointments and tasks")
	case cardForm(to) && class != classContact:
		return skip(SkipNotContactItem, "the target holds contacts")
	case !mailStore(to) && !calendarForm(to) && !cardForm(to) && file:
		return skip(SkipNotMail, "a calendar or card file is not an Outlook item here; convert it with FromICalendar or FromVCard")
	case !mailStore(to) && !calendarForm(to) && !cardForm(to) && olm && (class != classMessage || to == item.FormatTNEF):
		return skip(SkipNotMAPIConvertible, "the record has no Outlook form here")
	}
	properties := FidelityNone
	if outlook {
		properties = FidelityLost
	}
	add([]item.Code{CodeFolderNameChanged, CodeLimitExceeded})
	if outlook || source == SourceMIME {
		add([]item.Code{mapi.DefectRecipientsIncomplete})
	}

	switch {
	case class != classMessage:
		// Appointments, tasks and contacts, as .ics and .vcf or their forms.
		content := FidelityApproximated
		note := "written as iCalendar or vCard"
		switch {
		case outlook && class == classCalendar:
			add(codesToICal)
		case outlook:
			add(codesToVCard)
		case olm:
			add(codesFromOLM)
		case mailStore(to) || to == item.FormatICS || to == item.FormatVCard:
			content, note = FidelityExact, "the file's own bytes"
		}
		if to == item.FormatJCal || to == item.FormatJCard || to == item.FormatXCal || to == item.FormatXCard {
			content = FidelityApproximated
			add(formCodes)
		}
		switch {
		case to == item.FormatMSG || to == item.FormatPST || to == item.FormatTNEF:
			properties, content, note = FidelityNone, FidelityExact, "every property as it is"
			if outlook {
				properties = FidelityExact
			}
			codes = []item.Code{CodeFolderNameChanged, CodeLimitExceeded}
			add(codesMSG, codesPST, []item.Code{tnef.CodeWriterLimit})
			set(content, properties, FidelityExact, folderLevel(to), note)
		default:
			set(content, properties, FidelityNone, FidelityDerived, note)
		}
	case mailStore(to):
		content, note := FidelityExact, "the message's own bytes"
		switch {
		case outlook:
			content, note = FidelityDerived, "converted by the rules of MS-OXCMAIL"
			add(codesToMIME)
		case olm:
			content, note = FidelityApproximated, "the message is built from the record's fields"
			add(codesFromOLM, []item.Code{CodeBccNotWritten})
		}
		flags := FidelityDerived
		switch to {
		case item.FormatEML:
			flags = FidelityLost
			add([]item.Code{CodeFlagsNotCarried, CodeKeywordsNotCarried})
		case item.FormatMbox:
			add([]item.Code{CodeFlagsWrittenAsHeader, CodeFlagsNotCarried, CodeKeywordsNormalized, CodeFolderFlattened,
				CodeEnvelopeDateUnknown, CodeFinalLineEndingAdded})
		case item.FormatMaildir:
			if !outlook {
				flags = FidelityExact
			}
			add([]item.Code{CodeKeywordsNormalized, CodeKeywordsNotCarried})
		case item.FormatEMLX:
			add([]item.Code{CodeKeywordsNotCarried})
		}
		set(content, properties, flags, FidelityDerived, note)
	default:
		flags := FidelityDerived
		content, note := FidelityApproximated, "converted to an Outlook item by the rules of MS-OXCMAIL"
		add(codesMSG)
		switch to {
		case item.FormatPST:
			add(codesPST)
		case item.FormatTNEF:
			add([]item.Code{tnef.CodeWriterLimit})
		}
		if outlook {
			content, properties, flags, note = FidelityExact, FidelityExact, FidelityExact, "every property as it is"
		} else {
			add(codesFromMIME, []item.Code{CodeFlagsNotCarried})
			if olm {
				add(codesFromOLM)
			}
		}
		set(content, properties, flags, folderLevel(to), note)
	}
	slices.Sort(codes)
	cell.Codes = slices.Compact(codes)
	return cell, true
}

func folderLevel(to item.Format) FidelityLevel {
	if to == item.FormatPST {
		return FidelityExact
	}
	return FidelityDerived
}
