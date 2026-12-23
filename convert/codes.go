package convert

import "recursiveai.org/go/onemail/item"

// The codes of the losses that conversions report. A code names the rule
// behind a loss and stays the same; the reason beside it may change.
const (
	// CodeAdditionalAlarms: an item has one reminder, the first alarm.
	CodeAdditionalAlarms item.Code = "additional-alarms"
	// CodeAdditionalAttendeesInReply: a reply names only the one who answers.
	CodeAdditionalAttendeesInReply item.Code = "additional-attendees-in-reply"
	// CodeAdditionalRecipientsInReply: a reply names only the organizer and the one who answers.
	CodeAdditionalRecipientsInReply item.Code = "additional-recipients-in-reply"
	// CodeAdditionalValueNotMapped: a value beyond those a contact has room for.
	CodeAdditionalValueNotMapped item.Code = "additional-value-not-mapped"
	// CodeAddressExtendedMerged: the extended part of an address joined the street.
	CodeAddressExtendedMerged item.Code = "address-extended-merged"
	// CodeAddressSpellingFromTransportHeader: an address is spelled as the received header had it.
	CodeAddressSpellingFromTransportHeader item.Code = "address-spelling-from-transport-header"
	// CodeAddressUnresolved: an Exchange address with no SMTP form.
	CodeAddressUnresolved item.Code = "address-unresolved"
	// CodeAlarmAfterStart: an alarm after the start, stored at the start.
	CodeAlarmAfterStart item.Code = "alarm-after-start"
	// CodeAlarmRelatedToEnd: an alarm relative to the end, stored relative to the start.
	CodeAlarmRelatedToEnd item.Code = "alarm-related-to-end"
	// CodeAlarmWithoutTrigger: an alarm with no usable trigger.
	CodeAlarmWithoutTrigger item.Code = "alarm-without-trigger"
	// CodeAllDayEnd: the end of an all-day event was moved to the day after its last.
	CodeAllDayEnd item.Code = "all-day-end"
	// CodeAllDayZoneNotCarried: an all-day event is written as dates, without its zone.
	CodeAllDayZoneNotCarried item.Code = "all-day-zone-not-carried"
	// CodeAmbiguousFirstInstance: the start of a series is not a day of its pattern.
	CodeAmbiguousFirstInstance item.Code = "ambiguous-first-instance"
	// CodeAmbiguousShortMonth: Outlook and RFC 5545 differ in months shorter than the day of the series.
	CodeAmbiguousShortMonth item.Code = "ambiguous-short-month"
	// CodeAttachmentByReference: an attachment that only names its content.
	CodeAttachmentByReference item.Code = "attachment-by-reference"
	// CodeAttachmentNotCarried: an attachment the target does not hold.
	CodeAttachmentNotCarried item.Code = "attachment-not-carried"
	// CodeAttachmentWithoutData: an attachment with no content, or with content
	// that cannot be read.
	CodeAttachmentWithoutData item.Code = "attachment-without-data"
	// CodeAttachmentIncomplete: part of an attachment's data was lost to damage
	// (see [item.Incomplete]). What is left of it is carried, or with
	// [WithoutIncompleteAttachments] nothing.
	CodeAttachmentIncomplete item.Code = "attachment-incomplete"
	// CodeAttendeeRoleNotCarried: a role with no recipient type.
	CodeAttendeeRoleNotCarried item.Code = "attendee-role-not-carried"
	// CodeAttendeeStatus: the status, type and response of the attendees of a record.
	CodeAttendeeStatus item.Code = "attendee-status"
	// CodeAttendeeTypeApproximated: a type of attendee stored as another.
	CodeAttendeeTypeApproximated item.Code = "attendee-type-approximated"
	// CodeAttendeeWithoutAddress: an attendee with no mail address.
	CodeAttendeeWithoutAddress item.Code = "attendee-without-address"
	// CodeAttendeeWithoutSMTPAddress: an attendee a mailto address cannot name.
	CodeAttendeeWithoutSMTPAddress item.Code = "attendee-without-smtp-address"
	// CodeBccNotWritten: blind recipients left out of a message.
	CodeBccNotWritten item.Code = "bcc-not-written"
	// CodeBodyLineBreaksNormalized: bare line breaks written as CRLF.
	CodeBodyLineBreaksNormalized item.Code = "body-line-breaks-normalized"
	// CodeClassNotMapped: a CLASS value with no sensitivity.
	CodeClassNotMapped item.Code = "class-not-mapped"
	// CodeCompositeTypeOnFlatData: a multipart or message type on plain content.
	CodeCompositeTypeOnFlatData item.Code = "composite-type-on-flat-data"
	// CodeDamagedStructure: a binary structure or embedded data that was damaged, and only partly used.
	CodeDamagedStructure item.Code = "damaged-structure"
	// CodeDateFromDeliveryTime: the date is the time of delivery.
	CodeDateFromDeliveryTime item.Code = "date-from-delivery-time"
	// CodeDateOnlyZone: a date read from an instant in UTC.
	CodeDateOnlyZone item.Code = "date-only-zone"
	// CodeDateSubSecondDropped: a fraction of a second left out.
	CodeDateSubSecondDropped item.Code = "date-sub-second-dropped"
	// CodeDateZoneNotStored: the zone of a date, which an item does not keep.
	CodeDateZoneNotStored item.Code = "date-zone-not-stored"
	// CodeDatesWithoutRecurrence: EXDATE or RDATE with no series.
	CodeDatesWithoutRecurrence item.Code = "dates-without-recurrence"
	// CodeDefaultValueNotWritten: a property holding its default.
	CodeDefaultValueNotWritten item.Code = "default-value-not-written"
	// CodeDerivedProperty: a value that follows from others that were carried.
	CodeDerivedProperty item.Code = "derived-property"
	// CodeDuplicateUIDNotConverted: a second event with the UID of another.
	CodeDuplicateUIDNotConverted item.Code = "duplicate-uid-not-converted"
	// CodeEmailSlotChanged: an address that comes back in another slot.
	CodeEmailSlotChanged item.Code = "email-slot-changed"
	// CodeEmbeddedMessageTooDeep: an attached message beyond the limits of depth
	// or number, or one that is attached to itself.
	CodeEmbeddedMessageTooDeep item.Code = "embedded-message-too-deep"
	// CodeEmptyValueNotWritten: a property that is empty, which the target does not write.
	CodeEmptyValueNotWritten item.Code = "empty-value-not-written"
	// CodeEndZoneIgnored: the end zone of a record, which differs from that of its start.
	CodeEndZoneIgnored item.Code = "end-zone-ignored"
	// CodeExchangeAddressNotExported: an Exchange address, which a vCard cannot hold.
	CodeExchangeAddressNotExported item.Code = "exchange-address-not-exported"
	// CodeExchangeAddressWrittenAsSMTP: an Exchange address written in its SMTP form.
	CodeExchangeAddressWrittenAsSMTP item.Code = "exchange-address-written-as-smtp"
	// CodeExdateNotOnPattern: an EXDATE for a day the series does not occupy.
	CodeExdateNotOnPattern item.Code = "exdate-not-on-pattern"
	// CodeExtraAuthorsNotMapped: authors beyond the first.
	CodeExtraAuthorsNotMapped item.Code = "extra-authors-not-mapped"
	// CodeFloatingTime: a time written without a zone.
	CodeFloatingTime item.Code = "floating-time"
	// CodeFloatingTimeAssumedUTC: a time without a zone, or a date, stored as UTC.
	CodeFloatingTimeAssumedUTC item.Code = "floating-time-assumed-utc"
	// CodeForwardNotificationHasNoMethod: a forward notification, for which RFC 5546 has no method.
	CodeForwardNotificationHasNoMethod item.Code = "forward-notification-has-no-method"
	// CodeGenderIdentityDropped: gender text beyond female or male.
	CodeGenderIdentityDropped item.Code = "gender-identity-dropped"
	// CodeGroupFlattened: an address group replaced by its members.
	CodeGroupFlattened item.Code = "group-flattened"
	// CodeHTMLFromRTF: the HTML body was taken from the RTF body.
	CodeHTMLFromRTF item.Code = "html-from-rtf"
	// CodeInReplyToFirstOnly: identifiers of In-Reply-To beyond the first.
	CodeInReplyToFirstOnly item.Code = "in-reply-to-first-only"
	// CodeInvalidMediaType: a media type that is not one.
	CodeInvalidMediaType item.Code = "invalid-media-type"
	// CodeKeyNotX509: a key that is not an X.509 certificate.
	CodeKeyNotX509 item.Code = "key-not-x509"
	// CodeKeywordSplit: a keyword holding a comma, which becomes two.
	CodeKeywordSplit item.Code = "keyword-split"
	// CodeLimitExceeded: something a limit of the conversion left out.
	CodeLimitExceeded item.Code = "limit-exceeded"
	// CodeMemberName: the name of a group member, which MEMBER does not hold.
	CodeMemberName item.Code = "member-name"
	// CodeMemberNotCarried: a list member with no mail address.
	CodeMemberNotCarried item.Code = "member-not-carried"
	// CodeMessageClassNotCarried: a class of item with no form in the target.
	CodeMessageClassNotCarried item.Code = "message-class-not-carried"
	// CodeMethodNotMapped: a METHOD with no message class.
	CodeMethodNotMapped item.Code = "method-not-mapped"
	// CodeChecksumMismatch: part of the source fails its checksum. It is all
	// there and is carried as stored, so it may be wrong.
	CodeChecksumMismatch item.Code = "checksum-mismatch"
	// CodeMissingTime: a time the target requires is absent.
	CodeMissingTime item.Code = "missing-time"
	// CodeMultipleRRules: more than one RRULE.
	CodeMultipleRRules item.Code = "multiple-rrules"
	// CodeNoContactMapping: a vCard property with no property of a contact.
	CodeNoContactMapping item.Code = "no-contact-mapping"
	// CodeNoEventOrTask: a calendar with no VEVENT or VTODO.
	CodeNoEventOrTask item.Code = "no-event-or-task"
	// CodeNoICalMapping: a MAPI property with no iCalendar form.
	CodeNoICalMapping item.Code = "no-ical-mapping"
	// CodeNoInternetMapping: a MAPI property with no form in a message.
	CodeNoInternetMapping item.Code = "no-internet-mapping"
	// CodeNoMAPIMapping: an iCalendar property with no MAPI form.
	CodeNoMAPIMapping item.Code = "no-mapi-mapping"
	// CodeNoVCardMapping: a MAPI property with no vCard form.
	CodeNoVCardMapping item.Code = "no-vcard-mapping"
	// CodeNotInThisVersion: something the chosen vCard version does not have.
	CodeNotInThisVersion item.Code = "not-in-this-version"
	// CodeOrgUnitsMerged: several organisation units joined into one department.
	CodeOrgUnitsMerged item.Code = "org-units-merged"
	// CodeOrganizerNotMailto: an organizer that is not a mail address.
	CodeOrganizerNotMailto item.Code = "organizer-not-mailto"
	// CodeOrganizerWithoutSMTPAddress: an organizer a mailto address cannot name.
	CodeOrganizerWithoutSMTPAddress item.Code = "organizer-without-smtp-address"
	// CodeOverrideNotOnPattern: a changed instance of a day the series does not occupy.
	CodeOverrideNotOnPattern item.Code = "override-not-on-pattern"
	// CodeOverrideWithoutSeries: a changed instance with no series to change.
	CodeOverrideWithoutSeries item.Code = "override-without-series"
	// CodeOverrideWithoutTimes: a changed instance that states no start.
	CodeOverrideWithoutTimes item.Code = "override-without-times"
	// CodeParameterNotMapped: a parameter of an attendee with no property of a recipient.
	CodeParameterNotMapped item.Code = "parameter-not-mapped"
	// CodePartHeaderNotMapped: a part header field with no property of an attachment.
	CodePartHeaderNotMapped item.Code = "part-header-not-mapped"
	// CodePartialDate: a date that lacks the year, month or day.
	CodePartialDate item.Code = "partial-date"
	// CodePartsTooDeep: multiparts nested too deeply to be read.
	CodePartsTooDeep item.Code = "parts-too-deep"
	// CodePartstatNotCarried: a participation status with no response status.
	CodePartstatNotCarried item.Code = "partstat-not-carried"
	// CodePhoneSlotChanged: a number that comes back as another of its kind.
	CodePhoneSlotChanged item.Code = "phone-slot-changed"
	// CodePhotoNotInline: a photo named by a URI, which is not fetched.
	CodePhotoNotInline item.Code = "photo-not-inline"
	// CodeRDatePeriodNotCarried: an RDATE given as a period.
	CodeRDatePeriodNotCarried item.Code = "rdate-period-not-carried"
	// CodeRDateWithoutException: an added instance that replaces no removed one.
	CodeRDateWithoutException item.Code = "rdate-without-exception"
	// CodeRSVPIsPerMessage: a response asked of some attendees only.
	CodeRSVPIsPerMessage item.Code = "rsvp-is-per-message"
	// CodeRTFBodyNotCarried: the compressed RTF body.
	CodeRTFBodyNotCarried item.Code = "rtf-body-not-carried"
	// CodeRTFCarriedAsTextRTF: an RTF body written as a text/rtf part.
	CodeRTFCarriedAsTextRTF item.Code = "rtf-carried-as-text-rtf"
	// CodeRTFRedundant: an RTF body that says nothing the other bodies do not.
	CodeRTFRedundant item.Code = "rtf-redundant"
	// CodeRTFUndecodable: an RTF body that cannot be read.
	CodeRTFUndecodable item.Code = "rtf-undecodable"
	// CodeRangeThisAndFutureNotCarried: a change of this and later instances, made to one.
	CodeRangeThisAndFutureNotCarried item.Code = "range-this-and-future-not-carried"
	// CodeRecurrenceKind: a kind of recurrence of a record with no iCalendar rule.
	CodeRecurrenceKind item.Code = "recurrence-kind"
	// CodeRecurrenceNotCarried: a task recurrence with no iCalendar form.
	CodeRecurrenceNotCarried item.Code = "recurrence-not-carried"
	// CodeRecurrenceNotMapped: a rule that fits no Outlook pattern; one event is kept and the reason says why.
	CodeRecurrenceNotMapped item.Code = "recurrence-not-mapped"
	// CodeRelativeRecurrence: a relative recurrence of a record, read from its names.
	CodeRelativeRecurrence item.Code = "relative-recurrence"
	// CodeRepeatedHeaderNotMapped: a repeated header field beyond the first.
	CodeRepeatedHeaderNotMapped item.Code = "repeated-header-not-mapped"
	// CodeReplyToUnresolved: a Reply-To entry with no address.
	CodeReplyToUnresolved item.Code = "reply-to-unresolved"
	// CodeStatusNotCarried: a VTODO STATUS that RFC 5545 does not define.
	CodeStatusNotCarried item.Code = "status-not-carried"
	// CodeStatusNotExported: a STATUS other than CANCELLED, which is never written back.
	CodeStatusNotExported item.Code = "status-not-exported"
	// CodeStoreBookkeeping: identifiers, flags and sizes that belong to the store an item was in.
	CodeStoreBookkeeping item.Code = "store-bookkeeping"
	// CodeSubMinuteTimeDropped: seconds in the times of a series.
	CodeSubMinuteTimeDropped item.Code = "sub-minute-time-dropped"
	// CodeSubjectPrefixMarkerRemoved: the marker of the subject prefix.
	CodeSubjectPrefixMarkerRemoved item.Code = "subject-prefix-marker-removed"
	// CodeTNEFMessageClassUsed: the message class is that of the TNEF part.
	CodeTNEFMessageClassUsed item.Code = "tnef-message-class-used"
	// CodeTNEFNotUsed: a TNEF part kept as an attachment.
	CodeTNEFNotUsed item.Code = "tnef-not-used"
	// CodeTNEFPartUnpacked: a TNEF part whose content is in the item.
	CodeTNEFPartUnpacked item.Code = "tnef-part-unpacked"
	// CodeTNEFPlainTextNotRendered: no plain text was made beside a TNEF part.
	CodeTNEFPlainTextNotRendered item.Code = "tnef-plain-text-not-rendered"
	// CodeTNEFPropertyIgnored: a TNEF property the header already set.
	CodeTNEFPropertyIgnored item.Code = "tnef-property-ignored"
	// CodeTNEFRecipientIgnored: a TNEF recipient the header does not name.
	CodeTNEFRecipientIgnored item.Code = "tnef-recipient-ignored"
	// CodeTNEFTrailingCRLFIgnored: a TNEF stream followed by CR LF was unpacked.
	CodeTNEFTrailingCRLFIgnored item.Code = "tnef-trailing-cr-lf-ignored"
	// CodeTaskCancelledAsDeferred: a cancelled task, stored as deferred.
	CodeTaskCancelledAsDeferred item.Code = "task-cancelled-as-deferred"
	// CodeTaskStatusWeakened: a waiting or deferred task, written IN-PROCESS.
	CodeTaskStatusWeakened item.Code = "task-status-weakened"
	// CodeTextFromRTF: the text body was taken from the RTF body.
	CodeTextFromRTF item.Code = "text-from-rtf"
	// CodeThreadIndexNotBase64: a Thread-Index that is not base64.
	CodeThreadIndexNotBase64 item.Code = "thread-index-not-base64"
	// CodeTimeOfDayDropped: the time of day of a value that holds a day.
	CodeTimeOfDayDropped item.Code = "time-of-day-dropped"
	// CodeTransportHeaderLineSkipped: a stored header line that is not a field.
	CodeTransportHeaderLineSkipped item.Code = "transport-header-line-skipped"
	// CodeTransportHeaderOverridden: a stored header field that disagreed with the properties.
	CodeTransportHeaderOverridden item.Code = "transport-header-overridden"
	// CodeTransportHeadersRewritten: the written header differs from the stored one.
	CodeTransportHeadersRewritten item.Code = "transport-headers-rewritten"
	// CodeUIDReplacedByGUID: a task UID that does not fit 16 bytes.
	CodeUIDReplacedByGUID item.Code = "uid-replaced-by-guid"
	// CodeUIDSynthesized: a UID made for an item that has none.
	CodeUIDSynthesized item.Code = "uid-synthesized"
	// CodeUnknownTimeZone: a zone that is neither defined nor known.
	CodeUnknownTimeZone item.Code = "unknown-time-zone"
	// CodeUnmapped: an element of an Outlook for Mac record with no form in the target.
	CodeUnmapped item.Code = "unmapped"
	// CodeUnsupportedCalendar: a recurrence with no iCalendar rule, written as one event.
	CodeUnsupportedCalendar item.Code = "unsupported-calendar"
	// CodeUnsupportedPhotoType: a photo that is not bmp, gif, jpeg or png.
	CodeUnsupportedPhotoType item.Code = "unsupported-photo-type"
	// CodeUserFieldSlotChanged: a user field that comes back in another slot.
	CodeUserFieldSlotChanged item.Code = "user-field-slot-changed"
	// CodeVCardBookkeeping: VERSION, PRODID and MAILER of a card.
	CodeVCardBookkeeping item.Code = "vcard-bookkeeping"
	// CodeValueOutOfRange: a value outside what the target accepts.
	CodeValueOutOfRange item.Code = "value-out-of-range"
)
