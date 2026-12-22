package mapi

// The canonical names of MS-OXPROPS: tagged properties by their ID, and named
// properties by their set and number or name. Where several tagged names share
// an ID, the type tells them apart.

// The property sets (MS-OXPROPS section 1.3.2).
var (
	// PSETIDAddress is PSETID_Address.
	PSETIDAddress = guid("00062004-0000-0000-c000-000000000046")
	// PSETIDAppointment is PSETID_Appointment.
	PSETIDAppointment = guid("00062002-0000-0000-c000-000000000046")
	// PSETIDAttachment is PSETID_Attachment.
	PSETIDAttachment = guid("96357f7f-59e1-47d0-99a7-46515c183b54")
	// PSETIDCalendarAssistant is PSETID_CalendarAssistant.
	PSETIDCalendarAssistant = guid("11000e07-b51b-40d6-af21-caa85edab1d0")
	// PSETIDCommon is PSETID_Common.
	PSETIDCommon = guid("00062008-0000-0000-c000-000000000046")
	// PSETIDLog is PSETID_Log.
	PSETIDLog = guid("0006200a-0000-0000-c000-000000000046")
	// PSETIDMeeting is PSETID_Meeting.
	PSETIDMeeting = guid("6ed8da90-450b-101b-98da-00aa003f1305")
	// PSETIDNote is PSETID_Note.
	PSETIDNote = guid("0006200e-0000-0000-c000-000000000046")
	// PSETIDPostRss is PSETID_PostRss.
	PSETIDPostRss = guid("00062041-0000-0000-c000-000000000046")
	// PSETIDSharing is PSETID_Sharing.
	PSETIDSharing = guid("00062040-0000-0000-c000-000000000046")
	// PSETIDTask is PSETID_Task.
	PSETIDTask = guid("00062003-0000-0000-c000-000000000046")
	// PSETIDUnifiedMessaging is PSETID_UnifiedMessaging.
	PSETIDUnifiedMessaging = guid("4442858e-a9e3-4e80-b900-317a210cc15b")
	// PSETIDXmlExtractedEntities is PSETID_XmlExtractedEntities.
	PSETIDXmlExtractedEntities = guid("23239608-685d-4732-9c55-4c95cb4e8e33")
	// PSInternetHeaders is PS_INTERNET_HEADERS.
	PSInternetHeaders = guid("00020386-0000-0000-c000-000000000046")
	// PSMapi is PS_MAPI.
	PSMapi = guid("00020328-0000-0000-c000-000000000046")
	// PSPublicStrings is PS_PUBLIC_STRINGS.
	PSPublicStrings = guid("00020329-0000-0000-c000-000000000046")
)

// The IDs of the tagged properties.
const (
	PidTagAccess                                                 ID = 0x0FF4
	PidTagAccessControlListData                                  ID = 0x3FE0
	PidTagAccessLevel                                            ID = 0x0FF7
	PidTagAccount                                                ID = 0x3A00
	PidTagAdditionalRenEntryIds                                  ID = 0x36D8
	PidTagAdditionalRenEntryIdsEx                                ID = 0x36D9
	PidTagAddressBookAuthorizedSenders                           ID = 0x8CD8
	PidTagAddressBookContainerId                                 ID = 0xFFFD
	PidTagAddressBookDeliveryContentLength                       ID = 0x806A
	PidTagAddressBookDisplayNamePrintable                        ID = 0x39FF
	PidTagAddressBookDisplayTypeExtended                         ID = 0x8C93
	PidTagAddressBookDistributionListExternalMemberCount         ID = 0x8CE3
	PidTagAddressBookDistributionListMemberCount                 ID = 0x8CE2
	PidTagAddressBookDistributionListMemberSubmitAccepted        ID = 0x8073
	PidTagAddressBookDistributionListMemberSubmitRejected        ID = 0x8CDA
	PidTagAddressBookDistributionListRejectMessagesFromDLMembers ID = 0x8CDB
	PidTagAddressBookEntryId                                     ID = 0x663B
	PidTagAddressBookExtensionAttribute1                         ID = 0x802D
	PidTagAddressBookExtensionAttribute10                        ID = 0x8036
	PidTagAddressBookExtensionAttribute11                        ID = 0x8C57
	PidTagAddressBookExtensionAttribute12                        ID = 0x8C58
	PidTagAddressBookExtensionAttribute13                        ID = 0x8C59
	PidTagAddressBookExtensionAttribute14                        ID = 0x8C60
	PidTagAddressBookExtensionAttribute15                        ID = 0x8C61
	PidTagAddressBookExtensionAttribute2                         ID = 0x802E
	PidTagAddressBookExtensionAttribute3                         ID = 0x802F
	PidTagAddressBookExtensionAttribute4                         ID = 0x8030
	PidTagAddressBookExtensionAttribute5                         ID = 0x8031
	PidTagAddressBookExtensionAttribute6                         ID = 0x8032
	PidTagAddressBookExtensionAttribute7                         ID = 0x8033
	PidTagAddressBookExtensionAttribute8                         ID = 0x8034
	PidTagAddressBookExtensionAttribute9                         ID = 0x8035
	PidTagAddressBookFolderPathname                              ID = 0x8004
	PidTagAddressBookHierarchicalChildDepartments                ID = 0x8C9A
	PidTagAddressBookHierarchicalDepartmentMembers               ID = 0x8C97
	PidTagAddressBookHierarchicalIsHierarchicalGroup             ID = 0x8CDD
	PidTagAddressBookHierarchicalParentDepartment                ID = 0x8C99
	PidTagAddressBookHierarchicalRootDepartment                  ID = 0x8C98
	PidTagAddressBookHierarchicalShowInDepartments               ID = 0x8C94
	PidTagAddressBookHomeMessageDatabase                         ID = 0x8006
	PidTagAddressBookIsMaster                                    ID = 0xFFFB
	PidTagAddressBookIsMemberOfDistributionList                  ID = 0x8008
	PidTagAddressBookManageDistributionList                      ID = 0x6704
	PidTagAddressBookManager                                     ID = 0x8005
	PidTagAddressBookManagerDistinguishedName                    ID = 0x8005
	PidTagAddressBookMember                                      ID = 0x8009
	PidTagAddressBookMessageId                                   ID = 0x674F
	PidTagAddressBookModerationEnabled                           ID = 0x8CB5
	PidTagAddressBookNetworkAddress                              ID = 0x8170
	PidTagAddressBookObjectDistinguishedName                     ID = 0x803C
	PidTagAddressBookObjectGuid                                  ID = 0x8C6D
	PidTagAddressBookOrganizationalUnitRootDistinguishedName     ID = 0x8CA8
	PidTagAddressBookOwner                                       ID = 0x800C
	PidTagAddressBookOwnerBackLink                               ID = 0x8024
	PidTagAddressBookParentEntryId                               ID = 0xFFFC
	PidTagAddressBookPhoneticCompanyName                         ID = 0x8C91
	PidTagAddressBookPhoneticDepartmentName                      ID = 0x8C90
	PidTagAddressBookPhoneticDisplayName                         ID = 0x8C92
	PidTagAddressBookPhoneticGivenName                           ID = 0x8C8E
	PidTagAddressBookPhoneticSurname                             ID = 0x8C8F
	PidTagAddressBookProxyAddresses                              ID = 0x800F
	PidTagAddressBookPublicDelegates                             ID = 0x8015
	PidTagAddressBookReports                                     ID = 0x800E
	PidTagAddressBookRoomCapacity                                ID = 0x0807
	PidTagAddressBookRoomContainers                              ID = 0x8C96
	PidTagAddressBookRoomDescription                             ID = 0x0809
	PidTagAddressBookSenderHintTranslations                      ID = 0x8CAC
	PidTagAddressBookSeniorityIndex                              ID = 0x8CA0
	PidTagAddressBookTargetAddress                               ID = 0x8011
	PidTagAddressBookUnauthorizedSenders                         ID = 0x8CD9
	PidTagAddressBookX509Certificate                             ID = 0x8C6A
	PidTagAddressType                                            ID = 0x3002
	PidTagAlternateRecipientAllowed                              ID = 0x0002
	PidTagAnr                                                    ID = 0x360C
	PidTagArchiveDate                                            ID = 0x301F
	PidTagArchivePeriod                                          ID = 0x301E
	PidTagArchiveTag                                             ID = 0x3018
	PidTagAssistant                                              ID = 0x3A30
	PidTagAssistantTelephoneNumber                               ID = 0x3A2E
	PidTagAssociated                                             ID = 0x67AA
	PidTagAttachAdditionalInformation                            ID = 0x370F
	PidTagAttachContentBase                                      ID = 0x3711
	PidTagAttachContentId                                        ID = 0x3712
	PidTagAttachContentLocation                                  ID = 0x3713
	PidTagAttachDataBinary                                       ID = 0x3701
	PidTagAttachDataObject                                       ID = 0x3701
	PidTagAttachEncoding                                         ID = 0x3702
	PidTagAttachExtension                                        ID = 0x3703
	PidTagAttachFilename                                         ID = 0x3704
	PidTagAttachFlags                                            ID = 0x3714
	PidTagAttachLongFilename                                     ID = 0x3707
	PidTagAttachLongPathname                                     ID = 0x370D
	PidTagAttachMethod                                           ID = 0x3705
	PidTagAttachMimeTag                                          ID = 0x370E
	PidTagAttachNumber                                           ID = 0x0E21
	PidTagAttachPathname                                         ID = 0x3708
	PidTagAttachPayloadClass                                     ID = 0x371A
	PidTagAttachPayloadProviderGuidString                        ID = 0x3719
	PidTagAttachRendering                                        ID = 0x3709
	PidTagAttachSize                                             ID = 0x0E20
	PidTagAttachTag                                              ID = 0x370A
	PidTagAttachTransportName                                    ID = 0x370C
	PidTagAttachmentContactPhoto                                 ID = 0x7FFF
	PidTagAttachmentFlags                                        ID = 0x7FFD
	PidTagAttachmentHidden                                       ID = 0x7FFE
	PidTagAttachmentLinkId                                       ID = 0x7FFA
	PidTagAttributeHidden                                        ID = 0x10F4
	PidTagAttributeReadOnly                                      ID = 0x10F6
	PidTagAutoForwardComment                                     ID = 0x0004
	PidTagAutoForwarded                                          ID = 0x0005
	PidTagAutoResponseSuppress                                   ID = 0x3FDF
	PidTagBirthday                                               ID = 0x3A42
	PidTagBlockStatus                                            ID = 0x1096
	PidTagBody                                                   ID = 0x1000
	PidTagBodyContentId                                          ID = 0x1015
	PidTagBodyContentLocation                                    ID = 0x1014
	PidTagBodyHtml                                               ID = 0x1013
	PidTagBusiness2TelephoneNumber                               ID = 0x3A1B
	PidTagBusiness2TelephoneNumbers                              ID = 0x3A1B
	PidTagBusinessFaxNumber                                      ID = 0x3A24
	PidTagBusinessHomePage                                       ID = 0x3A51
	PidTagBusinessTelephoneNumber                                ID = 0x3A08
	PidTagCallId                                                 ID = 0x6806
	PidTagCallbackTelephoneNumber                                ID = 0x3A02
	PidTagCarTelephoneNumber                                     ID = 0x3A1E
	PidTagCdoRecurrenceid                                        ID = 0x10C5
	PidTagChangeKey                                              ID = 0x65E2
	PidTagChangeNumber                                           ID = 0x67A4
	PidTagChildrensNames                                         ID = 0x3A58
	PidTagClientActions                                          ID = 0x6645
	PidTagClientActivelyEditingUntil                             ID = 0x3700
	PidTagClientSubmitTime                                       ID = 0x0039
	PidTagCodePageId                                             ID = 0x66C3
	PidTagComment                                                ID = 0x3004
	PidTagCompanyMainTelephoneNumber                             ID = 0x3A57
	PidTagCompanyName                                            ID = 0x3A16
	PidTagComputerNetworkName                                    ID = 0x3A49
	PidTagConflictEntryId                                        ID = 0x3FF0
	PidTagContainerClass                                         ID = 0x3613
	PidTagContainerContents                                      ID = 0x360F
	PidTagContainerFlags                                         ID = 0x3600
	PidTagContainerHierarchy                                     ID = 0x360E
	PidTagContentCount                                           ID = 0x3602
	PidTagContentFilterSpamConfidenceLevel                       ID = 0x4076
	PidTagContentUnreadCount                                     ID = 0x3603
	PidTagConversationId                                         ID = 0x3013
	PidTagConversationIndex                                      ID = 0x0071
	PidTagConversationIndexTracking                              ID = 0x3016
	PidTagConversationTopic                                      ID = 0x0070
	PidTagCountry                                                ID = 0x3A26
	PidTagCreationTime                                           ID = 0x3007
	PidTagCreatorEntryId                                         ID = 0x3FF9
	PidTagCreatorName                                            ID = 0x3FF8
	PidTagCustomerId                                             ID = 0x3A4A
	PidTagDamBackPatched                                         ID = 0x6647
	PidTagDamOriginalEntryId                                     ID = 0x6646
	PidTagDefaultPostMessageClass                                ID = 0x36E5
	PidTagDeferredActionMessageOriginalEntryId                   ID = 0x6741
	PidTagDeferredDeliveryTime                                   ID = 0x000F
	PidTagDeferredSendNumber                                     ID = 0x3FEB
	PidTagDeferredSendTime                                       ID = 0x3FEF
	PidTagDeferredSendUnits                                      ID = 0x3FEC
	PidTagDelegateFlags                                          ID = 0x686B
	PidTagDelegatedByRule                                        ID = 0x3FE3
	PidTagDeleteAfterSubmit                                      ID = 0x0E01
	PidTagDeletedCountTotal                                      ID = 0x670B
	PidTagDeletedOn                                              ID = 0x668F
	PidTagDeliverTime                                            ID = 0x0010
	PidTagDepartmentName                                         ID = 0x3A18
	PidTagDepth                                                  ID = 0x3005
	PidTagDisplayBcc                                             ID = 0x0E02
	PidTagDisplayCc                                              ID = 0x0E03
	PidTagDisplayName                                            ID = 0x3001
	PidTagDisplayNamePrefix                                      ID = 0x3A45
	PidTagDisplayTo                                              ID = 0x0E04
	PidTagDisplayType                                            ID = 0x3900
	PidTagDisplayTypeEx                                          ID = 0x3905
	PidTagEmailAddress                                           ID = 0x3003
	PidTagEndDate                                                ID = 0x0061
	PidTagEntryId                                                ID = 0x0FFF
	PidTagExceptionEndTime                                       ID = 0x7FFC
	PidTagExceptionReplaceTime                                   ID = 0x7FF9
	PidTagExceptionStartTime                                     ID = 0x7FFB
	PidTagExchangeNTSecurityDescriptor                           ID = 0x0E84
	PidTagExpiryNumber                                           ID = 0x3FED
	PidTagExpiryTime                                             ID = 0x0015
	PidTagExpiryUnits                                            ID = 0x3FEE
	PidTagExtendedFolderFlags                                    ID = 0x36DA
	PidTagExtendedRuleMessageActions                             ID = 0x0E99
	PidTagExtendedRuleMessageCondition                           ID = 0x0E9A
	PidTagExtendedRuleSizeLimit                                  ID = 0x0E9B
	PidTagFaxNumberOfPages                                       ID = 0x6804
	PidTagFlagCompleteTime                                       ID = 0x1091
	PidTagFlagStatus                                             ID = 0x1090
	PidTagFlatUrlName                                            ID = 0x670E
	PidTagFolderAssociatedContents                               ID = 0x3610
	PidTagFolderFlags                                            ID = 0x66A8
	PidTagFolderId                                               ID = 0x6748
	PidTagFolderType                                             ID = 0x3601
	PidTagFollowupIcon                                           ID = 0x1095
	PidTagFreeBusyCountMonths                                    ID = 0x6869
	PidTagFreeBusyEntryIds                                       ID = 0x36E4
	PidTagFreeBusyMessageEmailAddress                            ID = 0x6849
	PidTagFreeBusyPublishEnd                                     ID = 0x6848
	PidTagFreeBusyPublishStart                                   ID = 0x6847
	PidTagFreeBusyRangeTimestamp                                 ID = 0x6868
	PidTagFtpSite                                                ID = 0x3A4C
	PidTagGatewayNeedsToRefresh                                  ID = 0x6846
	PidTagGender                                                 ID = 0x3A4D
	PidTagGeneration                                             ID = 0x3A05
	PidTagGivenName                                              ID = 0x3A06
	PidTagGovernmentIdNumber                                     ID = 0x3A07
	PidTagHasAttachments                                         ID = 0x0E1B
	PidTagHasDeferredActionMessages                              ID = 0x3FEA
	PidTagHasNamedProperties                                     ID = 0x664A
	PidTagHasRules                                               ID = 0x663A
	PidTagHierRev                                                ID = 0x4082
	PidTagHierarchyChangeNumber                                  ID = 0x663E
	PidTagHobbies                                                ID = 0x3A43
	PidTagHome2TelephoneNumber                                   ID = 0x3A2F
	PidTagHome2TelephoneNumbers                                  ID = 0x3A2F
	PidTagHomeAddressCity                                        ID = 0x3A59
	PidTagHomeAddressCountry                                     ID = 0x3A5A
	PidTagHomeAddressPostOfficeBox                               ID = 0x3A5E
	PidTagHomeAddressPostalCode                                  ID = 0x3A5B
	PidTagHomeAddressStateOrProvince                             ID = 0x3A5C
	PidTagHomeAddressStreet                                      ID = 0x3A5D
	PidTagHomeFaxNumber                                          ID = 0x3A25
	PidTagHomeTelephoneNumber                                    ID = 0x3A09
	PidTagHtml                                                   ID = 0x1013
	PidTagICalendarEndTime                                       ID = 0x10C4
	PidTagICalendarReminderNextTime                              ID = 0x10CA
	PidTagICalendarStartTime                                     ID = 0x10C3
	PidTagIconIndex                                              ID = 0x1080
	PidTagImportance                                             ID = 0x0017
	PidTagInConflict                                             ID = 0x666C
	PidTagInReplyToId                                            ID = 0x1042
	PidTagInitialDetailsPane                                     ID = 0x3F08
	PidTagInitials                                               ID = 0x3A0A
	PidTagInstID                                                 ID = 0x674D
	PidTagInstanceKey                                            ID = 0x0FF6
	PidTagInstanceNum                                            ID = 0x674E
	PidTagInternetCodepage                                       ID = 0x3FDE
	PidTagInternetMailOverrideFormat                             ID = 0x5902
	PidTagInternetMessageId                                      ID = 0x1035
	PidTagInternetReferences                                     ID = 0x1039
	PidTagIpmAppointmentEntryId                                  ID = 0x36D0
	PidTagIpmArchiveEntryId                                      ID = 0x35FF
	PidTagIpmContactEntryId                                      ID = 0x36D1
	PidTagIpmDraftsEntryId                                       ID = 0x36D7
	PidTagIpmJournalEntryId                                      ID = 0x36D2
	PidTagIpmNoteEntryId                                         ID = 0x36D3
	PidTagIpmTaskEntryId                                         ID = 0x36D4
	PidTagIsdnNumber                                             ID = 0x3A2D
	PidTagJunkAddRecipientsToSafeSendersList                     ID = 0x6103
	PidTagJunkIncludeContacts                                    ID = 0x6100
	PidTagJunkPermanentlyDelete                                  ID = 0x6102
	PidTagJunkPhishingEnableLinks                                ID = 0x6107
	PidTagJunkThreshold                                          ID = 0x6101
	PidTagKeyword                                                ID = 0x3A0B
	PidTagLanguage                                               ID = 0x3A0C
	PidTagLastModificationTime                                   ID = 0x3008
	PidTagLastModifierEntryId                                    ID = 0x3FFB
	PidTagLastModifierName                                       ID = 0x3FFA
	PidTagLastVerbExecuted                                       ID = 0x1081
	PidTagLastVerbExecutionTime                                  ID = 0x1082
	PidTagListHelp                                               ID = 0x1043
	PidTagListSubscribe                                          ID = 0x1044
	PidTagListUnsubscribe                                        ID = 0x1045
	PidTagLocalCommitTime                                        ID = 0x6709
	PidTagLocalCommitTimeMax                                     ID = 0x670A
	PidTagLocaleId                                               ID = 0x66A1
	PidTagLocality                                               ID = 0x3A27
	PidTagLocation                                               ID = 0x3A0D
	PidTagMailboxOwnerEntryId                                    ID = 0x661B
	PidTagMailboxOwnerName                                       ID = 0x661C
	PidTagManagerName                                            ID = 0x3A4E
	PidTagMappingSignature                                       ID = 0x0FF8
	PidTagMaximumSubmitMessageSize                               ID = 0x666D
	PidTagMemberId                                               ID = 0x6671
	PidTagMemberName                                             ID = 0x6672
	PidTagMemberRights                                           ID = 0x6673
	PidTagMessageAttachments                                     ID = 0x0E13
	PidTagMessageCcMe                                            ID = 0x0058
	PidTagMessageClass                                           ID = 0x001A
	PidTagMessageCodepage                                        ID = 0x3FFD
	PidTagMessageDeliveryTime                                    ID = 0x0E06
	PidTagMessageEditorFormat                                    ID = 0x5909
	PidTagMessageFlags                                           ID = 0x0E07
	PidTagMessageHandlingSystemCommonName                        ID = 0x3A0F
	PidTagMessageLocaleId                                        ID = 0x3FF1
	PidTagMessageRecipientMe                                     ID = 0x0059
	PidTagMessageRecipients                                      ID = 0x0E12
	PidTagMessageSize                                            ID = 0x0E08
	PidTagMessageSizeExtended                                    ID = 0x0E08
	PidTagMessageStatus                                          ID = 0x0E17
	PidTagMessageSubmissionId                                    ID = 0x0047
	PidTagMessageToMe                                            ID = 0x0057
	PidTagMid                                                    ID = 0x674A
	PidTagMiddleName                                             ID = 0x3A44
	PidTagMimeSkeleton                                           ID = 0x64F0
	PidTagMobileTelephoneNumber                                  ID = 0x3A1C
	PidTagNativeBody                                             ID = 0x1016
	PidTagNextSendAcct                                           ID = 0x0E29
	PidTagNickname                                               ID = 0x3A4F
	PidTagNonDeliveryReportDiagCode                              ID = 0x0C05
	PidTagNonDeliveryReportReasonCode                            ID = 0x0C04
	PidTagNonDeliveryReportStatusCode                            ID = 0x0C20
	PidTagNormalizedSubject                                      ID = 0x0E1D
	PidTagObjectType                                             ID = 0x0FFE
	PidTagOfficeLocation                                         ID = 0x3A19
	PidTagOfflineAddressBookContainerGuid                        ID = 0x6802
	PidTagOfflineAddressBookDistinguishedName                    ID = 0x6804
	PidTagOfflineAddressBookMessageClass                         ID = 0x6803
	PidTagOfflineAddressBookName                                 ID = 0x6800
	PidTagOfflineAddressBookSequence                             ID = 0x6801
	PidTagOfflineAddressBookTruncatedProperties                  ID = 0x6805
	PidTagOrdinalMost                                            ID = 0x36E2
	PidTagOrganizationalIdNumber                                 ID = 0x3A10
	PidTagOriginalAuthorEntryId                                  ID = 0x004C
	PidTagOriginalAuthorName                                     ID = 0x004D
	PidTagOriginalDeliveryTime                                   ID = 0x0055
	PidTagOriginalDisplayBcc                                     ID = 0x0072
	PidTagOriginalDisplayCc                                      ID = 0x0073
	PidTagOriginalDisplayTo                                      ID = 0x0074
	PidTagOriginalEntryId                                        ID = 0x3A12
	PidTagOriginalMessageClass                                   ID = 0x004B
	PidTagOriginalMessageId                                      ID = 0x1046
	PidTagOriginalSenderAddressType                              ID = 0x0066
	PidTagOriginalSenderEmailAddress                             ID = 0x0067
	PidTagOriginalSenderEntryId                                  ID = 0x005B
	PidTagOriginalSenderName                                     ID = 0x005A
	PidTagOriginalSenderSearchKey                                ID = 0x005C
	PidTagOriginalSensitivity                                    ID = 0x002E
	PidTagOriginalSentRepresentingAddressType                    ID = 0x0068
	PidTagOriginalSentRepresentingEmailAddress                   ID = 0x0069
	PidTagOriginalSentRepresentingEntryId                        ID = 0x005E
	PidTagOriginalSentRepresentingName                           ID = 0x005D
	PidTagOriginalSentRepresentingSearchKey                      ID = 0x005F
	PidTagOriginalSubject                                        ID = 0x0049
	PidTagOriginalSubmitTime                                     ID = 0x004E
	PidTagOriginatorDeliveryReportRequested                      ID = 0x0023
	PidTagOriginatorNonDeliveryReportRequested                   ID = 0x0C08
	PidTagOscSyncEnabled                                         ID = 0x7C24
	PidTagOtherAddressCity                                       ID = 0x3A5F
	PidTagOtherAddressCountry                                    ID = 0x3A60
	PidTagOtherAddressPostOfficeBox                              ID = 0x3A64
	PidTagOtherAddressPostalCode                                 ID = 0x3A61
	PidTagOtherAddressStateOrProvince                            ID = 0x3A62
	PidTagOtherAddressStreet                                     ID = 0x3A63
	PidTagOtherTelephoneNumber                                   ID = 0x3A1F
	PidTagOutOfOfficeState                                       ID = 0x661D
	PidTagOwnerAppointmentId                                     ID = 0x0062
	PidTagPagerTelephoneNumber                                   ID = 0x3A21
	PidTagParentEntryId                                          ID = 0x0E09
	PidTagParentFolderId                                         ID = 0x6749
	PidTagParentKey                                              ID = 0x0025
	PidTagParentSourceKey                                        ID = 0x65E1
	PidTagPersonalHomePage                                       ID = 0x3A50
	PidTagPolicyTag                                              ID = 0x3019
	PidTagPostOfficeBox                                          ID = 0x3A2B
	PidTagPostalAddress                                          ID = 0x3A15
	PidTagPostalCode                                             ID = 0x3A2A
	PidTagPredecessorChangeList                                  ID = 0x65E3
	PidTagPrimaryFaxNumber                                       ID = 0x3A23
	PidTagPrimarySendAccount                                     ID = 0x0E28
	PidTagPrimaryTelephoneNumber                                 ID = 0x3A1A
	PidTagPriority                                               ID = 0x0026
	PidTagProcessed                                              ID = 0x7D01
	PidTagProfession                                             ID = 0x3A46
	PidTagProhibitReceiveQuota                                   ID = 0x666A
	PidTagProhibitSendQuota                                      ID = 0x666E
	PidTagPurportedSenderDomain                                  ID = 0x4083
	PidTagRadioTelephoneNumber                                   ID = 0x3A1D
	PidTagRead                                                   ID = 0x0E69
	PidTagReadReceiptAddressType                                 ID = 0x4029
	PidTagReadReceiptEmailAddress                                ID = 0x402A
	PidTagReadReceiptEntryId                                     ID = 0x0046
	PidTagReadReceiptName                                        ID = 0x402B
	PidTagReadReceiptRequested                                   ID = 0x0029
	PidTagReadReceiptSearchKey                                   ID = 0x0053
	PidTagReadReceiptSmtpAddress                                 ID = 0x5D05
	PidTagReceiptTime                                            ID = 0x002A
	PidTagReceivedByAddressType                                  ID = 0x0075
	PidTagReceivedByEmailAddress                                 ID = 0x0076
	PidTagReceivedByEntryId                                      ID = 0x003F
	PidTagReceivedByName                                         ID = 0x0040
	PidTagReceivedBySearchKey                                    ID = 0x0051
	PidTagReceivedBySmtpAddress                                  ID = 0x5D07
	PidTagReceivedRepresentingAddressType                        ID = 0x0077
	PidTagReceivedRepresentingEmailAddress                       ID = 0x0078
	PidTagReceivedRepresentingEntryId                            ID = 0x0043
	PidTagReceivedRepresentingName                               ID = 0x0044
	PidTagReceivedRepresentingSearchKey                          ID = 0x0052
	PidTagReceivedRepresentingSmtpAddress                        ID = 0x5D08
	PidTagRecipientDisplayName                                   ID = 0x5FF6
	PidTagRecipientEntryId                                       ID = 0x5FF7
	PidTagRecipientFlags                                         ID = 0x5FFD
	PidTagRecipientOrder                                         ID = 0x5FDF
	PidTagRecipientProposed                                      ID = 0x5FE1
	PidTagRecipientProposedEndTime                               ID = 0x5FE4
	PidTagRecipientProposedStartTime                             ID = 0x5FE3
	PidTagRecipientReassignmentProhibited                        ID = 0x002B
	PidTagRecipientTrackStatus                                   ID = 0x5FFF
	PidTagRecipientTrackStatusTime                               ID = 0x5FFB
	PidTagRecipientType                                          ID = 0x0C15
	PidTagRecordKey                                              ID = 0x0FF9
	PidTagReferredByName                                         ID = 0x3A47
	PidTagRemindersOnlineEntryId                                 ID = 0x36D5
	PidTagRemoteMessageTransferAgent                             ID = 0x0C21
	PidTagRenderingPosition                                      ID = 0x370B
	PidTagReplyRecipientEntries                                  ID = 0x004F
	PidTagReplyRecipientNames                                    ID = 0x0050
	PidTagReplyRequested                                         ID = 0x0C17
	PidTagReplyTemplateId                                        ID = 0x65C2
	PidTagReplyTime                                              ID = 0x0030
	PidTagReportDisposition                                      ID = 0x0080
	PidTagReportDispositionMode                                  ID = 0x0081
	PidTagReportEntryId                                          ID = 0x0045
	PidTagReportName                                             ID = 0x003A
	PidTagReportSearchKey                                        ID = 0x0054
	PidTagReportTag                                              ID = 0x0031
	PidTagReportText                                             ID = 0x1001
	PidTagReportTime                                             ID = 0x0032
	PidTagReportingMessageTransferAgent                          ID = 0x6820
	PidTagResolveMethod                                          ID = 0x3FE7
	PidTagResponseRequested                                      ID = 0x0063
	PidTagResponsibility                                         ID = 0x0E0F
	PidTagRetentionDate                                          ID = 0x301C
	PidTagRetentionFlags                                         ID = 0x301D
	PidTagRetentionPeriod                                        ID = 0x301A
	PidTagRights                                                 ID = 0x6639
	PidTagRoamingDatatypes                                       ID = 0x7C06
	PidTagRoamingDictionary                                      ID = 0x7C07
	PidTagRoamingXmlStream                                       ID = 0x7C08
	PidTagRowType                                                ID = 0x0FF5
	PidTagRowid                                                  ID = 0x3000
	PidTagRtfCompressed                                          ID = 0x1009
	PidTagRtfInSync                                              ID = 0x0E1F
	PidTagRuleActionNumber                                       ID = 0x6650
	PidTagRuleActionType                                         ID = 0x6649
	PidTagRuleActions                                            ID = 0x6680
	PidTagRuleCondition                                          ID = 0x6679
	PidTagRuleError                                              ID = 0x6648
	PidTagRuleFolderEntryId                                      ID = 0x6651
	PidTagRuleId                                                 ID = 0x6674
	PidTagRuleIds                                                ID = 0x6675
	PidTagRuleLevel                                              ID = 0x6683
	PidTagRuleMessageLevel                                       ID = 0x65ED
	PidTagRuleMessageName                                        ID = 0x65EC
	PidTagRuleMessageProvider                                    ID = 0x65EB
	PidTagRuleMessageProviderData                                ID = 0x65EE
	PidTagRuleMessageSequence                                    ID = 0x65F3
	PidTagRuleMessageState                                       ID = 0x65E9
	PidTagRuleMessageUserFlags                                   ID = 0x65EA
	PidTagRuleName                                               ID = 0x6682
	PidTagRuleProvider                                           ID = 0x6681
	PidTagRuleProviderData                                       ID = 0x6684
	PidTagRuleSequence                                           ID = 0x6676
	PidTagRuleState                                              ID = 0x6677
	PidTagRuleUserFlags                                          ID = 0x6678
	PidTagRwRulesStream                                          ID = 0x6802
	PidTagScheduleInfoAppointmentTombstone                       ID = 0x686A
	PidTagScheduleInfoAutoAcceptAppointments                     ID = 0x686D
	PidTagScheduleInfoDelegateEntryIds                           ID = 0x6845
	PidTagScheduleInfoDelegateNames                              ID = 0x6844
	PidTagScheduleInfoDelegateNamesW                             ID = 0x684A
	PidTagScheduleInfoDelegatorWantsCopy                         ID = 0x6842
	PidTagScheduleInfoDelegatorWantsInfo                         ID = 0x684B
	PidTagScheduleInfoDisallowOverlappingAppts                   ID = 0x686F
	PidTagScheduleInfoDisallowRecurringAppts                     ID = 0x686E
	PidTagScheduleInfoDontMailDelegates                          ID = 0x6843
	PidTagScheduleInfoFreeBusy                                   ID = 0x686C
	PidTagScheduleInfoFreeBusyAway                               ID = 0x6856
	PidTagScheduleInfoFreeBusyBusy                               ID = 0x6854
	PidTagScheduleInfoFreeBusyMerged                             ID = 0x6850
	PidTagScheduleInfoFreeBusyTentative                          ID = 0x6852
	PidTagScheduleInfoMonthsAway                                 ID = 0x6855
	PidTagScheduleInfoMonthsBusy                                 ID = 0x6853
	PidTagScheduleInfoMonthsMerged                               ID = 0x684F
	PidTagScheduleInfoMonthsTentative                            ID = 0x6851
	PidTagScheduleInfoResourceType                               ID = 0x6841
	PidTagSchedulePlusFreeBusyEntryId                            ID = 0x6622
	PidTagScriptData                                             ID = 0x0004
	PidTagSearchFolderDefinition                                 ID = 0x6845
	PidTagSearchFolderEfpFlags                                   ID = 0x6848
	PidTagSearchFolderExpiration                                 ID = 0x683A
	PidTagSearchFolderId                                         ID = 0x6842
	PidTagSearchFolderLastUsed                                   ID = 0x6834
	PidTagSearchFolderRecreateInfo                               ID = 0x6844
	PidTagSearchFolderStorageType                                ID = 0x6846
	PidTagSearchFolderTag                                        ID = 0x6847
	PidTagSearchFolderTemplateId                                 ID = 0x6841
	PidTagSearchKey                                              ID = 0x300B
	PidTagSecurityDescriptorAsXml                                ID = 0x0E6A
	PidTagSelectable                                             ID = 0x3609
	PidTagSendInternetEncoding                                   ID = 0x3A71
	PidTagSendRichInfo                                           ID = 0x3A40
	PidTagSenderAddressType                                      ID = 0x0C1E
	PidTagSenderEmailAddress                                     ID = 0x0C1F
	PidTagSenderEntryId                                          ID = 0x0C19
	PidTagSenderIdStatus                                         ID = 0x4079
	PidTagSenderName                                             ID = 0x0C1A
	PidTagSenderSearchKey                                        ID = 0x0C1D
	PidTagSenderSmtpAddress                                      ID = 0x5D01
	PidTagSenderTelephoneNumber                                  ID = 0x6802
	PidTagSensitivity                                            ID = 0x0036
	PidTagSentMailSvrEID                                         ID = 0x6740
	PidTagSentRepresentingAddressType                            ID = 0x0064
	PidTagSentRepresentingEmailAddress                           ID = 0x0065
	PidTagSentRepresentingEntryId                                ID = 0x0041
	PidTagSentRepresentingFlags                                  ID = 0x401A
	PidTagSentRepresentingName                                   ID = 0x0042
	PidTagSentRepresentingSearchKey                              ID = 0x003B
	PidTagSentRepresentingSmtpAddress                            ID = 0x5D02
	PidTagSerializedReplidGuidMap                                ID = 0x6638
	PidTagSmtpAddress                                            ID = 0x39FE
	PidTagSortLocaleId                                           ID = 0x6705
	PidTagSourceKey                                              ID = 0x65E0
	PidTagSpokenName                                             ID = 0x8CC2
	PidTagSpouseName                                             ID = 0x3A48
	PidTagStartDate                                              ID = 0x0060
	PidTagStartDateEtc                                           ID = 0x301B
	PidTagStateOrProvince                                        ID = 0x3A28
	PidTagStoreEntryId                                           ID = 0x0FFB
	PidTagStoreState                                             ID = 0x340E
	PidTagStoreSupportMask                                       ID = 0x340D
	PidTagStreetAddress                                          ID = 0x3A29
	PidTagSubfolders                                             ID = 0x360A
	PidTagSubject                                                ID = 0x0037
	PidTagSubjectPrefix                                          ID = 0x003D
	PidTagSupplementaryInfo                                      ID = 0x0C1B
	PidTagSurname                                                ID = 0x3A11
	PidTagSwappedToDoData                                        ID = 0x0E2D
	PidTagSwappedToDoStore                                       ID = 0x0E2C
	PidTagTargetEntryId                                          ID = 0x3010
	PidTagTelecommunicationsDeviceForDeafTelephoneNumber         ID = 0x3A4B
	PidTagTelexNumber                                            ID = 0x3A2C
	PidTagTemplateData                                           ID = 0x0001
	PidTagTemplateid                                             ID = 0x3902
	PidTagTextAttachmentCharset                                  ID = 0x371B
	PidTagThumbnailPhoto                                         ID = 0x8C9E
	PidTagTitle                                                  ID = 0x3A17
	PidTagTnefCorrelationKey                                     ID = 0x007F
	PidTagToDoItemFlags                                          ID = 0x0E2B
	PidTagTransmittableDisplayName                               ID = 0x3A20
	PidTagTransportMessageHeaders                                ID = 0x007D
	PidTagTrustSender                                            ID = 0x0E79
	PidTagUserCertificate                                        ID = 0x3A22
	PidTagUserEntryId                                            ID = 0x6619
	PidTagUserX509Certificate                                    ID = 0x3A70
	PidTagViewDescriptorBinary                                   ID = 0x7001
	PidTagViewDescriptorName                                     ID = 0x7006
	PidTagViewDescriptorStrings                                  ID = 0x7002
	PidTagViewDescriptorVersion                                  ID = 0x7007
	PidTagVoiceMessageAttachmentOrder                            ID = 0x6805
	PidTagVoiceMessageDuration                                   ID = 0x6801
	PidTagVoiceMessageSenderName                                 ID = 0x6803
	PidTagWeddingAnniversary                                     ID = 0x3A41
	PidTagWlinkAddressBookEID                                    ID = 0x6854
	PidTagWlinkAddressBookStoreEID                               ID = 0x6891
	PidTagWlinkCalendarColor                                     ID = 0x6853
	PidTagWlinkClientID                                          ID = 0x6890
	PidTagWlinkEntryId                                           ID = 0x684C
	PidTagWlinkFlags                                             ID = 0x684A
	PidTagWlinkFolderType                                        ID = 0x684F
	PidTagWlinkGroupClsid                                        ID = 0x6850
	PidTagWlinkGroupHeaderID                                     ID = 0x6842
	PidTagWlinkGroupName                                         ID = 0x6851
	PidTagWlinkOrdinal                                           ID = 0x684B
	PidTagWlinkROGroupType                                       ID = 0x6892
	PidTagWlinkRecordKey                                         ID = 0x684D
	PidTagWlinkSaveStamp                                         ID = 0x6847
	PidTagWlinkSection                                           ID = 0x6852
	PidTagWlinkStoreEntryId                                      ID = 0x684E
	PidTagWlinkType                                              ID = 0x6849
)

// The numbered named properties.
var (
	PidLidAddressBookProviderArrayType              = PropertyName{Set: PSETIDAddress, LID: 0x8029}
	PidLidAddressBookProviderEmailList              = PropertyName{Set: PSETIDAddress, LID: 0x8028}
	PidLidAddressCountryCode                        = PropertyName{Set: PSETIDAddress, LID: 0x80DD}
	PidLidAgingDontAgeMe                            = PropertyName{Set: PSETIDCommon, LID: 0x850E}
	PidLidAllAttendeesString                        = PropertyName{Set: PSETIDAppointment, LID: 0x8238}
	PidLidAllowExternalCheck                        = PropertyName{Set: PSETIDAppointment, LID: 0x8246}
	PidLidAnniversaryEventEntryId                   = PropertyName{Set: PSETIDAddress, LID: 0x804E}
	PidLidAppointmentAuxiliaryFlags                 = PropertyName{Set: PSETIDAppointment, LID: 0x8207}
	PidLidAppointmentColor                          = PropertyName{Set: PSETIDAppointment, LID: 0x8214}
	PidLidAppointmentCounterProposal                = PropertyName{Set: PSETIDAppointment, LID: 0x8257}
	PidLidAppointmentDuration                       = PropertyName{Set: PSETIDAppointment, LID: 0x8213}
	PidLidAppointmentEndDate                        = PropertyName{Set: PSETIDAppointment, LID: 0x8211}
	PidLidAppointmentEndTime                        = PropertyName{Set: PSETIDAppointment, LID: 0x8210}
	PidLidAppointmentEndWhole                       = PropertyName{Set: PSETIDAppointment, LID: 0x820E}
	PidLidAppointmentLastSequence                   = PropertyName{Set: PSETIDAppointment, LID: 0x8203}
	PidLidAppointmentMessageClass                   = PropertyName{Set: PSETIDMeeting, LID: 0x0024}
	PidLidAppointmentNotAllowPropose                = PropertyName{Set: PSETIDAppointment, LID: 0x825A}
	PidLidAppointmentProposalNumber                 = PropertyName{Set: PSETIDAppointment, LID: 0x8259}
	PidLidAppointmentProposedDuration               = PropertyName{Set: PSETIDAppointment, LID: 0x8256}
	PidLidAppointmentProposedEndWhole               = PropertyName{Set: PSETIDAppointment, LID: 0x8251}
	PidLidAppointmentProposedStartWhole             = PropertyName{Set: PSETIDAppointment, LID: 0x8250}
	PidLidAppointmentRecur                          = PropertyName{Set: PSETIDAppointment, LID: 0x8216}
	PidLidAppointmentReplyName                      = PropertyName{Set: PSETIDAppointment, LID: 0x8230}
	PidLidAppointmentReplyTime                      = PropertyName{Set: PSETIDAppointment, LID: 0x8220}
	PidLidAppointmentSequence                       = PropertyName{Set: PSETIDAppointment, LID: 0x8201}
	PidLidAppointmentSequenceTime                   = PropertyName{Set: PSETIDAppointment, LID: 0x8202}
	PidLidAppointmentStartDate                      = PropertyName{Set: PSETIDAppointment, LID: 0x8212}
	PidLidAppointmentStartTime                      = PropertyName{Set: PSETIDAppointment, LID: 0x820F}
	PidLidAppointmentStartWhole                     = PropertyName{Set: PSETIDAppointment, LID: 0x820D}
	PidLidAppointmentStateFlags                     = PropertyName{Set: PSETIDAppointment, LID: 0x8217}
	PidLidAppointmentSubType                        = PropertyName{Set: PSETIDAppointment, LID: 0x8215}
	PidLidAppointmentTimeZoneDefinitionEndDisplay   = PropertyName{Set: PSETIDAppointment, LID: 0x825F}
	PidLidAppointmentTimeZoneDefinitionRecur        = PropertyName{Set: PSETIDAppointment, LID: 0x8260}
	PidLidAppointmentTimeZoneDefinitionStartDisplay = PropertyName{Set: PSETIDAppointment, LID: 0x825E}
	PidLidAppointmentUnsendableRecipients           = PropertyName{Set: PSETIDAppointment, LID: 0x825D}
	PidLidAppointmentUpdateTime                     = PropertyName{Set: PSETIDAppointment, LID: 0x8226}
	PidLidAttendeeCriticalChange                    = PropertyName{Set: PSETIDMeeting, LID: 0x0001}
	PidLidAutoFillLocation                          = PropertyName{Set: PSETIDAppointment, LID: 0x823A}
	PidLidAutoLog                                   = PropertyName{Set: PSETIDAddress, LID: 0x8025}
	PidLidAutoProcessState                          = PropertyName{Set: PSETIDCommon, LID: 0x851A}
	PidLidAutoStartCheck                            = PropertyName{Set: PSETIDAppointment, LID: 0x8244}
	PidLidBilling                                   = PropertyName{Set: PSETIDCommon, LID: 0x8535}
	PidLidBirthdayEventEntryId                      = PropertyName{Set: PSETIDAddress, LID: 0x804D}
	PidLidBirthdayLocal                             = PropertyName{Set: PSETIDAddress, LID: 0x80DE}
	PidLidBusinessCardCardPicture                   = PropertyName{Set: PSETIDAddress, LID: 0x8041}
	PidLidBusinessCardDisplayDefinition             = PropertyName{Set: PSETIDAddress, LID: 0x8040}
	PidLidBusyStatus                                = PropertyName{Set: PSETIDAppointment, LID: 0x8205}
	PidLidCalendarType                              = PropertyName{Set: PSETIDMeeting, LID: 0x001C}
	PidLidCategories                                = PropertyName{Set: PSPublicStrings, LID: 0x9000}
	PidLidCcAttendeesString                         = PropertyName{Set: PSETIDAppointment, LID: 0x823C}
	PidLidChangeHighlight                           = PropertyName{Set: PSETIDAppointment, LID: 0x8204}
	PidLidClassification                            = PropertyName{Set: PSETIDCommon, LID: 0x85B6}
	PidLidClassificationDescription                 = PropertyName{Set: PSETIDCommon, LID: 0x85B7}
	PidLidClassificationGuid                        = PropertyName{Set: PSETIDCommon, LID: 0x85B8}
	PidLidClassificationKeep                        = PropertyName{Set: PSETIDCommon, LID: 0x85BA}
	PidLidClassified                                = PropertyName{Set: PSETIDCommon, LID: 0x85B5}
	PidLidCleanGlobalObjectId                       = PropertyName{Set: PSETIDMeeting, LID: 0x0023}
	PidLidClientIntent                              = PropertyName{Set: PSETIDCalendarAssistant, LID: 0x0015}
	PidLidClipEnd                                   = PropertyName{Set: PSETIDAppointment, LID: 0x8236}
	PidLidClipStart                                 = PropertyName{Set: PSETIDAppointment, LID: 0x8235}
	PidLidCollaborateDoc                            = PropertyName{Set: PSETIDAppointment, LID: 0x8247}
	PidLidCommonEnd                                 = PropertyName{Set: PSETIDCommon, LID: 0x8517}
	PidLidCommonStart                               = PropertyName{Set: PSETIDCommon, LID: 0x8516}
	PidLidCompanies                                 = PropertyName{Set: PSETIDCommon, LID: 0x8539}
	PidLidConferencingCheck                         = PropertyName{Set: PSETIDAppointment, LID: 0x8240}
	PidLidConferencingType                          = PropertyName{Set: PSETIDAppointment, LID: 0x8241}
	PidLidContactCharacterSet                       = PropertyName{Set: PSETIDAddress, LID: 0x8023}
	PidLidContactItemData                           = PropertyName{Set: PSETIDAddress, LID: 0x8007}
	PidLidContactLinkEntry                          = PropertyName{Set: PSETIDCommon, LID: 0x8585}
	PidLidContactLinkGlobalAddressListLinkId        = PropertyName{Set: PSETIDAddress, LID: 0x80E8}
	PidLidContactLinkGlobalAddressListLinkState     = PropertyName{Set: PSETIDAddress, LID: 0x80E6}
	PidLidContactLinkLinkRejectHistory              = PropertyName{Set: PSETIDAddress, LID: 0x80E5}
	PidLidContactLinkName                           = PropertyName{Set: PSETIDCommon, LID: 0x8586}
	PidLidContactLinkSMTPAddressCache               = PropertyName{Set: PSETIDAddress, LID: 0x80E3}
	PidLidContactLinkSearchKey                      = PropertyName{Set: PSETIDCommon, LID: 0x8584}
	PidLidContactLinkedGlobalAddressListEntryId     = PropertyName{Set: PSETIDAddress, LID: 0x80E2}
	PidLidContactUserField1                         = PropertyName{Set: PSETIDAddress, LID: 0x804F}
	PidLidContactUserField2                         = PropertyName{Set: PSETIDAddress, LID: 0x8050}
	PidLidContactUserField3                         = PropertyName{Set: PSETIDAddress, LID: 0x8051}
	PidLidContactUserField4                         = PropertyName{Set: PSETIDAddress, LID: 0x8052}
	PidLidContacts                                  = PropertyName{Set: PSETIDCommon, LID: 0x853A}
	PidLidConversationActionLastAppliedTime         = PropertyName{Set: PSETIDCommon, LID: 0x85CA}
	PidLidConversationActionMaxDeliveryTime         = PropertyName{Set: PSETIDCommon, LID: 0x85C8}
	PidLidConversationActionMoveFolderEid           = PropertyName{Set: PSETIDCommon, LID: 0x85C6}
	PidLidConversationActionMoveStoreEid            = PropertyName{Set: PSETIDCommon, LID: 0x85C7}
	PidLidConversationActionVersion                 = PropertyName{Set: PSETIDCommon, LID: 0x85CB}
	PidLidConversationProcessed                     = PropertyName{Set: PSETIDCommon, LID: 0x85C9}
	PidLidCurrentVersion                            = PropertyName{Set: PSETIDCommon, LID: 0x8552}
	PidLidCurrentVersionName                        = PropertyName{Set: PSETIDCommon, LID: 0x8554}
	PidLidDayInterval                               = PropertyName{Set: PSETIDMeeting, LID: 0x0011}
	PidLidDayOfMonth                                = PropertyName{Set: PSETIDCommon, LID: 0x1000}
	PidLidDelegateMail                              = PropertyName{Set: PSETIDMeeting, LID: 0x0009}
	PidLidDepartment                                = PropertyName{Set: PSETIDAddress, LID: 0x8010}
	PidLidDirectory                                 = PropertyName{Set: PSETIDAppointment, LID: 0x8242}
	PidLidDistributionListChecksum                  = PropertyName{Set: PSETIDAddress, LID: 0x804C}
	PidLidDistributionListMembers                   = PropertyName{Set: PSETIDAddress, LID: 0x8055}
	PidLidDistributionListName                      = PropertyName{Set: PSETIDAddress, LID: 0x8053}
	PidLidDistributionListOneOffMembers             = PropertyName{Set: PSETIDAddress, LID: 0x8054}
	PidLidDistributionListStream                    = PropertyName{Set: PSETIDAddress, LID: 0x8064}
	PidLidEmail1AddressType                         = PropertyName{Set: PSETIDAddress, LID: 0x8082}
	PidLidEmail1DisplayName                         = PropertyName{Set: PSETIDAddress, LID: 0x8080}
	PidLidEmail1EmailAddress                        = PropertyName{Set: PSETIDAddress, LID: 0x8083}
	PidLidEmail1OriginalDisplayName                 = PropertyName{Set: PSETIDAddress, LID: 0x8084}
	PidLidEmail1OriginalEntryId                     = PropertyName{Set: PSETIDAddress, LID: 0x8085}
	PidLidEmail2AddressType                         = PropertyName{Set: PSETIDAddress, LID: 0x8092}
	PidLidEmail2DisplayName                         = PropertyName{Set: PSETIDAddress, LID: 0x8090}
	PidLidEmail2EmailAddress                        = PropertyName{Set: PSETIDAddress, LID: 0x8093}
	PidLidEmail2OriginalDisplayName                 = PropertyName{Set: PSETIDAddress, LID: 0x8094}
	PidLidEmail2OriginalEntryId                     = PropertyName{Set: PSETIDAddress, LID: 0x8095}
	PidLidEmail3AddressType                         = PropertyName{Set: PSETIDAddress, LID: 0x80A2}
	PidLidEmail3DisplayName                         = PropertyName{Set: PSETIDAddress, LID: 0x80A0}
	PidLidEmail3EmailAddress                        = PropertyName{Set: PSETIDAddress, LID: 0x80A3}
	PidLidEmail3OriginalDisplayName                 = PropertyName{Set: PSETIDAddress, LID: 0x80A4}
	PidLidEmail3OriginalEntryId                     = PropertyName{Set: PSETIDAddress, LID: 0x80A5}
	PidLidEndRecurrenceDate                         = PropertyName{Set: PSETIDMeeting, LID: 0x000F}
	PidLidEndRecurrenceTime                         = PropertyName{Set: PSETIDMeeting, LID: 0x0010}
	PidLidExceptionReplaceTime                      = PropertyName{Set: PSETIDAppointment, LID: 0x8228}
	PidLidFExceptionalAttendees                     = PropertyName{Set: PSETIDAppointment, LID: 0x822B}
	PidLidFExceptionalBody                          = PropertyName{Set: PSETIDAppointment, LID: 0x8206}
	PidLidFInvited                                  = PropertyName{Set: PSETIDAppointment, LID: 0x8229}
	PidLidFOthersAppointment                        = PropertyName{Set: PSETIDAppointment, LID: 0x822F}
	PidLidFax1AddressType                           = PropertyName{Set: PSETIDAddress, LID: 0x80B2}
	PidLidFax1EmailAddress                          = PropertyName{Set: PSETIDAddress, LID: 0x80B3}
	PidLidFax1OriginalDisplayName                   = PropertyName{Set: PSETIDAddress, LID: 0x80B4}
	PidLidFax1OriginalEntryId                       = PropertyName{Set: PSETIDAddress, LID: 0x80B5}
	PidLidFax2AddressType                           = PropertyName{Set: PSETIDAddress, LID: 0x80C2}
	PidLidFax2EmailAddress                          = PropertyName{Set: PSETIDAddress, LID: 0x80C3}
	PidLidFax2OriginalDisplayName                   = PropertyName{Set: PSETIDAddress, LID: 0x80C4}
	PidLidFax2OriginalEntryId                       = PropertyName{Set: PSETIDAddress, LID: 0x80C5}
	PidLidFax3AddressType                           = PropertyName{Set: PSETIDAddress, LID: 0x80D2}
	PidLidFax3EmailAddress                          = PropertyName{Set: PSETIDAddress, LID: 0x80D3}
	PidLidFax3OriginalDisplayName                   = PropertyName{Set: PSETIDAddress, LID: 0x80D4}
	PidLidFax3OriginalEntryId                       = PropertyName{Set: PSETIDAddress, LID: 0x80D5}
	PidLidFileUnder                                 = PropertyName{Set: PSETIDAddress, LID: 0x8005}
	PidLidFileUnderId                               = PropertyName{Set: PSETIDAddress, LID: 0x8006}
	PidLidFileUnderList                             = PropertyName{Set: PSETIDAddress, LID: 0x8026}
	PidLidFlagRequest                               = PropertyName{Set: PSETIDCommon, LID: 0x8530}
	PidLidFlagString                                = PropertyName{Set: PSETIDCommon, LID: 0x85C0}
	PidLidForwardInstance                           = PropertyName{Set: PSETIDAppointment, LID: 0x820A}
	PidLidForwardNotificationRecipients             = PropertyName{Set: PSETIDAppointment, LID: 0x8261}
	PidLidFreeBusyLocation                          = PropertyName{Set: PSETIDAddress, LID: 0x80D8}
	PidLidGlobalObjectId                            = PropertyName{Set: PSETIDMeeting, LID: 0x0003}
	PidLidHasPicture                                = PropertyName{Set: PSETIDAddress, LID: 0x8015}
	PidLidHomeAddress                               = PropertyName{Set: PSETIDAddress, LID: 0x801A}
	PidLidHomeAddressCountryCode                    = PropertyName{Set: PSETIDAddress, LID: 0x80DA}
	PidLidHtml                                      = PropertyName{Set: PSETIDAddress, LID: 0x802B}
	PidLidICalendarDayOfWeekMask                    = PropertyName{Set: PSETIDCommon, LID: 0x1001}
	PidLidInboundICalStream                         = PropertyName{Set: PSETIDAppointment, LID: 0x827A}
	PidLidInfoPathFormName                          = PropertyName{Set: PSETIDCommon, LID: 0x85B1}
	PidLidInstantMessagingAddress                   = PropertyName{Set: PSETIDAddress, LID: 0x8062}
	PidLidIntendedBusyStatus                        = PropertyName{Set: PSETIDAppointment, LID: 0x8224}
	PidLidInternetAccountName                       = PropertyName{Set: PSETIDCommon, LID: 0x8580}
	PidLidInternetAccountStamp                      = PropertyName{Set: PSETIDCommon, LID: 0x8581}
	PidLidIsContactLinked                           = PropertyName{Set: PSETIDAddress, LID: 0x80E0}
	PidLidIsException                               = PropertyName{Set: PSETIDMeeting, LID: 0x000A}
	PidLidIsRecurring                               = PropertyName{Set: PSETIDMeeting, LID: 0x0005}
	PidLidIsSilent                                  = PropertyName{Set: PSETIDMeeting, LID: 0x0004}
	PidLidLinkedTaskItems                           = PropertyName{Set: PSETIDAppointment, LID: 0x820C}
	PidLidLocation                                  = PropertyName{Set: PSETIDAppointment, LID: 0x8208}
	PidLidLogDocumentPosted                         = PropertyName{Set: PSETIDLog, LID: 0x8711}
	PidLidLogDocumentPrinted                        = PropertyName{Set: PSETIDLog, LID: 0x870E}
	PidLidLogDocumentRouted                         = PropertyName{Set: PSETIDLog, LID: 0x8710}
	PidLidLogDocumentSaved                          = PropertyName{Set: PSETIDLog, LID: 0x870F}
	PidLidLogDuration                               = PropertyName{Set: PSETIDLog, LID: 0x8707}
	PidLidLogEnd                                    = PropertyName{Set: PSETIDLog, LID: 0x8708}
	PidLidLogFlags                                  = PropertyName{Set: PSETIDLog, LID: 0x870C}
	PidLidLogStart                                  = PropertyName{Set: PSETIDLog, LID: 0x8706}
	PidLidLogType                                   = PropertyName{Set: PSETIDLog, LID: 0x8700}
	PidLidLogTypeDesc                               = PropertyName{Set: PSETIDLog, LID: 0x8712}
	PidLidMeetingType                               = PropertyName{Set: PSETIDMeeting, LID: 0x0026}
	PidLidMeetingWorkspaceUrl                       = PropertyName{Set: PSETIDAppointment, LID: 0x8209}
	PidLidMonthInterval                             = PropertyName{Set: PSETIDMeeting, LID: 0x0013}
	PidLidMonthOfYear                               = PropertyName{Set: PSETIDCommon, LID: 0x1006}
	PidLidMonthOfYearMask                           = PropertyName{Set: PSETIDMeeting, LID: 0x0017}
	PidLidNetShowUrl                                = PropertyName{Set: PSETIDAppointment, LID: 0x8248}
	PidLidNoEndDateFlag                             = PropertyName{Set: PSETIDCommon, LID: 0x100B}
	PidLidNonSendBccTrackStatus                     = PropertyName{Set: PSETIDCommon, LID: 0x8545}
	PidLidNonSendCcTrackStatus                      = PropertyName{Set: PSETIDCommon, LID: 0x8544}
	PidLidNonSendToTrackStatus                      = PropertyName{Set: PSETIDCommon, LID: 0x8543}
	PidLidNonSendableBcc                            = PropertyName{Set: PSETIDCommon, LID: 0x8538}
	PidLidNonSendableCc                             = PropertyName{Set: PSETIDCommon, LID: 0x8537}
	PidLidNonSendableTo                             = PropertyName{Set: PSETIDCommon, LID: 0x8536}
	PidLidNoteColor                                 = PropertyName{Set: PSETIDNote, LID: 0x8B00}
	PidLidNoteHeight                                = PropertyName{Set: PSETIDNote, LID: 0x8B03}
	PidLidNoteWidth                                 = PropertyName{Set: PSETIDNote, LID: 0x8B02}
	PidLidNoteX                                     = PropertyName{Set: PSETIDNote, LID: 0x8B04}
	PidLidNoteY                                     = PropertyName{Set: PSETIDNote, LID: 0x8B05}
	PidLidOccurrences                               = PropertyName{Set: PSETIDCommon, LID: 0x1005}
	PidLidOldLocation                               = PropertyName{Set: PSETIDMeeting, LID: 0x0028}
	PidLidOldRecurrenceType                         = PropertyName{Set: PSETIDMeeting, LID: 0x0018}
	PidLidOldWhenEndWhole                           = PropertyName{Set: PSETIDMeeting, LID: 0x002A}
	PidLidOldWhenStartWhole                         = PropertyName{Set: PSETIDMeeting, LID: 0x0029}
	PidLidOnlinePassword                            = PropertyName{Set: PSETIDAppointment, LID: 0x8249}
	PidLidOptionalAttendees                         = PropertyName{Set: PSETIDMeeting, LID: 0x0007}
	PidLidOrganizerAlias                            = PropertyName{Set: PSETIDAppointment, LID: 0x8243}
	PidLidOriginalStoreEntryId                      = PropertyName{Set: PSETIDAppointment, LID: 0x8237}
	PidLidOtherAddress                              = PropertyName{Set: PSETIDAddress, LID: 0x801C}
	PidLidOtherAddressCountryCode                   = PropertyName{Set: PSETIDAddress, LID: 0x80DC}
	PidLidOwnerCriticalChange                       = PropertyName{Set: PSETIDMeeting, LID: 0x001A}
	PidLidOwnerName                                 = PropertyName{Set: PSETIDAppointment, LID: 0x822E}
	PidLidPendingStateForSiteMailboxDocument        = PropertyName{Set: PSETIDCommon, LID: 0x85E0}
	PidLidPercentComplete                           = PropertyName{Set: PSETIDTask, LID: 0x8102}
	PidLidPostRssChannel                            = PropertyName{Set: PSETIDPostRss, LID: 0x8904}
	PidLidPostRssChannelLink                        = PropertyName{Set: PSETIDPostRss, LID: 0x8900}
	PidLidPostRssItemGuid                           = PropertyName{Set: PSETIDPostRss, LID: 0x8903}
	PidLidPostRssItemHash                           = PropertyName{Set: PSETIDPostRss, LID: 0x8902}
	PidLidPostRssItemLink                           = PropertyName{Set: PSETIDPostRss, LID: 0x8901}
	PidLidPostRssItemXml                            = PropertyName{Set: PSETIDPostRss, LID: 0x8905}
	PidLidPostRssSubscription                       = PropertyName{Set: PSETIDPostRss, LID: 0x8906}
	PidLidPostalAddressId                           = PropertyName{Set: PSETIDAddress, LID: 0x8022}
	PidLidPrivate                                   = PropertyName{Set: PSETIDCommon, LID: 0x8506}
	PidLidPromptSendUpdate                          = PropertyName{Set: PSETIDCommon, LID: 0x8045}
	PidLidRecurrenceDuration                        = PropertyName{Set: PSETIDCommon, LID: 0x100D}
	PidLidRecurrencePattern                         = PropertyName{Set: PSETIDAppointment, LID: 0x8232}
	PidLidRecurrenceType                            = PropertyName{Set: PSETIDAppointment, LID: 0x8231}
	PidLidRecurring                                 = PropertyName{Set: PSETIDAppointment, LID: 0x8223}
	PidLidReferenceEntryId                          = PropertyName{Set: PSETIDCommon, LID: 0x85BD}
	PidLidReminderDelta                             = PropertyName{Set: PSETIDCommon, LID: 0x8501}
	PidLidReminderFileParameter                     = PropertyName{Set: PSETIDCommon, LID: 0x851F}
	PidLidReminderOverride                          = PropertyName{Set: PSETIDCommon, LID: 0x851C}
	PidLidReminderPlaySound                         = PropertyName{Set: PSETIDCommon, LID: 0x851E}
	PidLidReminderSet                               = PropertyName{Set: PSETIDCommon, LID: 0x8503}
	PidLidReminderSignalTime                        = PropertyName{Set: PSETIDCommon, LID: 0x8560}
	PidLidReminderTime                              = PropertyName{Set: PSETIDCommon, LID: 0x8502}
	PidLidReminderTimeDate                          = PropertyName{Set: PSETIDCommon, LID: 0x8505}
	PidLidReminderTimeTime                          = PropertyName{Set: PSETIDCommon, LID: 0x8504}
	PidLidReminderType                              = PropertyName{Set: PSETIDCommon, LID: 0x851D}
	PidLidRemoteStatus                              = PropertyName{Set: PSETIDCommon, LID: 0x8511}
	PidLidRequiredAttendees                         = PropertyName{Set: PSETIDMeeting, LID: 0x0006}
	PidLidResourceAttendees                         = PropertyName{Set: PSETIDMeeting, LID: 0x0008}
	PidLidResponseStatus                            = PropertyName{Set: PSETIDAppointment, LID: 0x8218}
	PidLidServerProcessed                           = PropertyName{Set: PSETIDCalendarAssistant, LID: 0x85CC}
	PidLidServerProcessingActions                   = PropertyName{Set: PSETIDCalendarAssistant, LID: 0x85CD}
	PidLidSharingAnonymity                          = PropertyName{Set: PSETIDSharing, LID: 0x8A19}
	PidLidSharingBindingEntryId                     = PropertyName{Set: PSETIDSharing, LID: 0x8A2D}
	PidLidSharingBrowseUrl                          = PropertyName{Set: PSETIDSharing, LID: 0x8A51}
	PidLidSharingCapabilities                       = PropertyName{Set: PSETIDSharing, LID: 0x8A17}
	PidLidSharingConfigurationUrl                   = PropertyName{Set: PSETIDSharing, LID: 0x8A24}
	PidLidSharingDataRangeEnd                       = PropertyName{Set: PSETIDSharing, LID: 0x8A45}
	PidLidSharingDataRangeStart                     = PropertyName{Set: PSETIDSharing, LID: 0x8A44}
	PidLidSharingDetail                             = PropertyName{Set: PSETIDSharing, LID: 0x8A2B}
	PidLidSharingExtensionXml                       = PropertyName{Set: PSETIDSharing, LID: 0x8A21}
	PidLidSharingFilter                             = PropertyName{Set: PSETIDSharing, LID: 0x8A13}
	PidLidSharingFlags                              = PropertyName{Set: PSETIDSharing, LID: 0x8A0A}
	PidLidSharingFlavor                             = PropertyName{Set: PSETIDSharing, LID: 0x8A18}
	PidLidSharingFolderEntryId                      = PropertyName{Set: PSETIDSharing, LID: 0x8A15}
	PidLidSharingIndexEntryId                       = PropertyName{Set: PSETIDSharing, LID: 0x8A2E}
	PidLidSharingInitiatorEntryId                   = PropertyName{Set: PSETIDSharing, LID: 0x8A09}
	PidLidSharingInitiatorName                      = PropertyName{Set: PSETIDSharing, LID: 0x8A07}
	PidLidSharingInitiatorSmtp                      = PropertyName{Set: PSETIDSharing, LID: 0x8A08}
	PidLidSharingInstanceGuid                       = PropertyName{Set: PSETIDSharing, LID: 0x8A1C}
	PidLidSharingLastAutoSyncTime                   = PropertyName{Set: PSETIDSharing, LID: 0x8A55}
	PidLidSharingLastSyncTime                       = PropertyName{Set: PSETIDSharing, LID: 0x8A1F}
	PidLidSharingLocalComment                       = PropertyName{Set: PSETIDSharing, LID: 0x8A4D}
	PidLidSharingLocalLastModificationTime          = PropertyName{Set: PSETIDSharing, LID: 0x8A23}
	PidLidSharingLocalName                          = PropertyName{Set: PSETIDSharing, LID: 0x8A0F}
	PidLidSharingLocalPath                          = PropertyName{Set: PSETIDSharing, LID: 0x8A0E}
	PidLidSharingLocalStoreUid                      = PropertyName{Set: PSETIDSharing, LID: 0x8A49}
	PidLidSharingLocalType                          = PropertyName{Set: PSETIDSharing, LID: 0x8A14}
	PidLidSharingLocalUid                           = PropertyName{Set: PSETIDSharing, LID: 0x8A10}
	PidLidSharingOriginalMessageEntryId             = PropertyName{Set: PSETIDSharing, LID: 0x8A29}
	PidLidSharingParentBindingEntryId               = PropertyName{Set: PSETIDSharing, LID: 0x8A5C}
	PidLidSharingParticipants                       = PropertyName{Set: PSETIDSharing, LID: 0x8A1E}
	PidLidSharingPermissions                        = PropertyName{Set: PSETIDSharing, LID: 0x8A1B}
	PidLidSharingProviderExtension                  = PropertyName{Set: PSETIDSharing, LID: 0x8A0B}
	PidLidSharingProviderGuid                       = PropertyName{Set: PSETIDSharing, LID: 0x8A01}
	PidLidSharingProviderName                       = PropertyName{Set: PSETIDSharing, LID: 0x8A02}
	PidLidSharingProviderUrl                        = PropertyName{Set: PSETIDSharing, LID: 0x8A03}
	PidLidSharingRangeEnd                           = PropertyName{Set: PSETIDSharing, LID: 0x8A47}
	PidLidSharingRangeStart                         = PropertyName{Set: PSETIDSharing, LID: 0x8A46}
	PidLidSharingReciprocation                      = PropertyName{Set: PSETIDSharing, LID: 0x8A1A}
	PidLidSharingRemoteByteSize                     = PropertyName{Set: PSETIDSharing, LID: 0x8A4B}
	PidLidSharingRemoteComment                      = PropertyName{Set: PSETIDSharing, LID: 0x8A2F}
	PidLidSharingRemoteCrc                          = PropertyName{Set: PSETIDSharing, LID: 0x8A4C}
	PidLidSharingRemoteLastModificationTime         = PropertyName{Set: PSETIDSharing, LID: 0x8A22}
	PidLidSharingRemoteMessageCount                 = PropertyName{Set: PSETIDSharing, LID: 0x8A4F}
	PidLidSharingRemoteName                         = PropertyName{Set: PSETIDSharing, LID: 0x8A05}
	PidLidSharingRemotePass                         = PropertyName{Set: PSETIDSharing, LID: 0x8A0D}
	PidLidSharingRemotePath                         = PropertyName{Set: PSETIDSharing, LID: 0x8A04}
	PidLidSharingRemoteStoreUid                     = PropertyName{Set: PSETIDSharing, LID: 0x8A48}
	PidLidSharingRemoteType                         = PropertyName{Set: PSETIDSharing, LID: 0x8A1D}
	PidLidSharingRemoteUid                          = PropertyName{Set: PSETIDSharing, LID: 0x8A06}
	PidLidSharingRemoteUser                         = PropertyName{Set: PSETIDSharing, LID: 0x8A0C}
	PidLidSharingRemoteVersion                      = PropertyName{Set: PSETIDSharing, LID: 0x8A5B}
	PidLidSharingResponseTime                       = PropertyName{Set: PSETIDSharing, LID: 0x8A28}
	PidLidSharingResponseType                       = PropertyName{Set: PSETIDSharing, LID: 0x8A27}
	PidLidSharingRoamLog                            = PropertyName{Set: PSETIDSharing, LID: 0x8A4E}
	PidLidSharingStart                              = PropertyName{Set: PSETIDSharing, LID: 0x8A25}
	PidLidSharingStatus                             = PropertyName{Set: PSETIDSharing, LID: 0x8A00}
	PidLidSharingStop                               = PropertyName{Set: PSETIDSharing, LID: 0x8A26}
	PidLidSharingSyncFlags                          = PropertyName{Set: PSETIDSharing, LID: 0x8A60}
	PidLidSharingSyncInterval                       = PropertyName{Set: PSETIDSharing, LID: 0x8A2A}
	PidLidSharingTimeToLive                         = PropertyName{Set: PSETIDSharing, LID: 0x8A2C}
	PidLidSharingTimeToLiveAuto                     = PropertyName{Set: PSETIDSharing, LID: 0x8A56}
	PidLidSharingWorkingHoursDays                   = PropertyName{Set: PSETIDSharing, LID: 0x8A42}
	PidLidSharingWorkingHoursEnd                    = PropertyName{Set: PSETIDSharing, LID: 0x8A41}
	PidLidSharingWorkingHoursStart                  = PropertyName{Set: PSETIDSharing, LID: 0x8A40}
	PidLidSharingWorkingHoursTimeZone               = PropertyName{Set: PSETIDSharing, LID: 0x8A43}
	PidLidSideEffects                               = PropertyName{Set: PSETIDCommon, LID: 0x8510}
	PidLidSingleBodyICal                            = PropertyName{Set: PSETIDAppointment, LID: 0x827B}
	PidLidSmartNoAttach                             = PropertyName{Set: PSETIDCommon, LID: 0x8514}
	PidLidSpamOriginalFolder                        = PropertyName{Set: PSETIDCommon, LID: 0x859C}
	PidLidStartRecurrenceDate                       = PropertyName{Set: PSETIDMeeting, LID: 0x000D}
	PidLidStartRecurrenceTime                       = PropertyName{Set: PSETIDMeeting, LID: 0x000E}
	PidLidTaskAcceptanceState                       = PropertyName{Set: PSETIDTask, LID: 0x812A}
	PidLidTaskAccepted                              = PropertyName{Set: PSETIDTask, LID: 0x8108}
	PidLidTaskActualEffort                          = PropertyName{Set: PSETIDTask, LID: 0x8110}
	PidLidTaskAssigner                              = PropertyName{Set: PSETIDTask, LID: 0x8121}
	PidLidTaskAssigners                             = PropertyName{Set: PSETIDTask, LID: 0x8117}
	PidLidTaskComplete                              = PropertyName{Set: PSETIDTask, LID: 0x811C}
	PidLidTaskCustomFlags                           = PropertyName{Set: PSETIDTask, LID: 0x8139}
	PidLidTaskDateCompleted                         = PropertyName{Set: PSETIDTask, LID: 0x810F}
	PidLidTaskDeadOccurrence                        = PropertyName{Set: PSETIDTask, LID: 0x8109}
	PidLidTaskDueDate                               = PropertyName{Set: PSETIDTask, LID: 0x8105}
	PidLidTaskEstimatedEffort                       = PropertyName{Set: PSETIDTask, LID: 0x8111}
	PidLidTaskFCreator                              = PropertyName{Set: PSETIDTask, LID: 0x811E}
	PidLidTaskFFixOffline                           = PropertyName{Set: PSETIDTask, LID: 0x812C}
	PidLidTaskFRecurring                            = PropertyName{Set: PSETIDTask, LID: 0x8126}
	PidLidTaskGlobalId                              = PropertyName{Set: PSETIDCommon, LID: 0x8519}
	PidLidTaskHistory                               = PropertyName{Set: PSETIDTask, LID: 0x811A}
	PidLidTaskLastDelegate                          = PropertyName{Set: PSETIDTask, LID: 0x8125}
	PidLidTaskLastUpdate                            = PropertyName{Set: PSETIDTask, LID: 0x8115}
	PidLidTaskLastUser                              = PropertyName{Set: PSETIDTask, LID: 0x8122}
	PidLidTaskMode                                  = PropertyName{Set: PSETIDCommon, LID: 0x8518}
	PidLidTaskMultipleRecipients                    = PropertyName{Set: PSETIDTask, LID: 0x8120}
	PidLidTaskNoCompute                             = PropertyName{Set: PSETIDTask, LID: 0x8124}
	PidLidTaskOrdinal                               = PropertyName{Set: PSETIDTask, LID: 0x8123}
	PidLidTaskOwner                                 = PropertyName{Set: PSETIDTask, LID: 0x811F}
	PidLidTaskOwnership                             = PropertyName{Set: PSETIDTask, LID: 0x8129}
	PidLidTaskRecurrence                            = PropertyName{Set: PSETIDTask, LID: 0x8116}
	PidLidTaskResetReminder                         = PropertyName{Set: PSETIDTask, LID: 0x8107}
	PidLidTaskRole                                  = PropertyName{Set: PSETIDTask, LID: 0x8127}
	PidLidTaskStartDate                             = PropertyName{Set: PSETIDTask, LID: 0x8104}
	PidLidTaskState                                 = PropertyName{Set: PSETIDTask, LID: 0x8113}
	PidLidTaskStatus                                = PropertyName{Set: PSETIDTask, LID: 0x8101}
	PidLidTaskStatusOnComplete                      = PropertyName{Set: PSETIDTask, LID: 0x8119}
	PidLidTaskUpdates                               = PropertyName{Set: PSETIDTask, LID: 0x811B}
	PidLidTaskVersion                               = PropertyName{Set: PSETIDTask, LID: 0x8112}
	PidLidTeamTask                                  = PropertyName{Set: PSETIDTask, LID: 0x8103}
	PidLidTimeZone                                  = PropertyName{Set: PSETIDMeeting, LID: 0x000C}
	PidLidTimeZoneDescription                       = PropertyName{Set: PSETIDAppointment, LID: 0x8234}
	PidLidTimeZoneStruct                            = PropertyName{Set: PSETIDAppointment, LID: 0x8233}
	PidLidToAttendeesString                         = PropertyName{Set: PSETIDAppointment, LID: 0x823B}
	PidLidToDoOrdinalDate                           = PropertyName{Set: PSETIDCommon, LID: 0x85A0}
	PidLidToDoSubOrdinal                            = PropertyName{Set: PSETIDCommon, LID: 0x85A1}
	PidLidToDoTitle                                 = PropertyName{Set: PSETIDCommon, LID: 0x85A4}
	PidLidUseTnef                                   = PropertyName{Set: PSETIDCommon, LID: 0x8582}
	PidLidValidFlagStringProof                      = PropertyName{Set: PSETIDCommon, LID: 0x85BF}
	PidLidVerbResponse                              = PropertyName{Set: PSETIDCommon, LID: 0x8524}
	PidLidVerbStream                                = PropertyName{Set: PSETIDCommon, LID: 0x8520}
	PidLidWeddingAnniversaryLocal                   = PropertyName{Set: PSETIDAddress, LID: 0x80DF}
	PidLidWeekInterval                              = PropertyName{Set: PSETIDMeeting, LID: 0x0012}
	PidLidWhere                                     = PropertyName{Set: PSETIDMeeting, LID: 0x0002}
	PidLidWorkAddress                               = PropertyName{Set: PSETIDAddress, LID: 0x801B}
	PidLidWorkAddressCity                           = PropertyName{Set: PSETIDAddress, LID: 0x8046}
	PidLidWorkAddressCountry                        = PropertyName{Set: PSETIDAddress, LID: 0x8049}
	PidLidWorkAddressCountryCode                    = PropertyName{Set: PSETIDAddress, LID: 0x80DB}
	PidLidWorkAddressPostOfficeBox                  = PropertyName{Set: PSETIDAddress, LID: 0x804A}
	PidLidWorkAddressPostalCode                     = PropertyName{Set: PSETIDAddress, LID: 0x8048}
	PidLidWorkAddressState                          = PropertyName{Set: PSETIDAddress, LID: 0x8047}
	PidLidWorkAddressStreet                         = PropertyName{Set: PSETIDAddress, LID: 0x8045}
	PidLidYearInterval                              = PropertyName{Set: PSETIDMeeting, LID: 0x0014}
	PidLidYomiCompanyName                           = PropertyName{Set: PSETIDAddress, LID: 0x802E}
	PidLidYomiFirstName                             = PropertyName{Set: PSETIDAddress, LID: 0x802C}
	PidLidYomiLastName                              = PropertyName{Set: PSETIDAddress, LID: 0x802D}
)

// The named properties known by a string.
var (
	PidNameAcceptLanguage                        = PropertyName{Set: PSInternetHeaders, Name: "Accept-Language"}
	PidNameApplicationName                       = PropertyName{Set: PSPublicStrings, Name: "AppName"}
	PidNameAttachmentMacContentType              = PropertyName{Set: PSETIDAttachment, Name: "AttachmentMacContentType"}
	PidNameAttachmentMacInfo                     = PropertyName{Set: PSETIDAttachment, Name: "AttachmentMacInfo"}
	PidNameAttachmentOriginalPermissionType      = PropertyName{Set: PSETIDAttachment, Name: "AttachmentOriginalPermissionType"}
	PidNameAttachmentPermissionType              = PropertyName{Set: PSETIDAttachment, Name: "AttachmentPermissionType"}
	PidNameAttachmentProviderType                = PropertyName{Set: PSETIDAttachment, Name: "AttachmentProviderType"}
	PidNameAudioNotes                            = PropertyName{Set: PSETIDUnifiedMessaging, Name: "UMAudioNotes"}
	PidNameAuthor                                = PropertyName{Set: PSPublicStrings, Name: "Author"}
	PidNameAutomaticSpeechRecognitionData        = PropertyName{Set: PSETIDUnifiedMessaging, Name: "AsrData"}
	PidNameBirthdayContactAttributionDisplayName = PropertyName{Set: PSETIDAddress, Name: "BirthdayContactAttributionDisplayName"}
	PidNameBirthdayContactEntryId                = PropertyName{Set: PSETIDAddress, Name: "BirthdayContactEntryId"}
	PidNameBirthdayContactPersonGuid             = PropertyName{Set: PSETIDAddress, Name: "BirthdayContactPersonGuid"}
	PidNameByteCount                             = PropertyName{Set: PSPublicStrings, Name: "ByteCount"}
	PidNameCalendarAttendeeRole                  = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:attendeerole"}
	PidNameCalendarBusystatus                    = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:busystatus"}
	PidNameCalendarContact                       = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:contact"}
	PidNameCalendarContactUrl                    = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:contacturl"}
	PidNameCalendarCreated                       = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:created"}
	PidNameCalendarDescriptionUrl                = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:descriptionurl"}
	PidNameCalendarDuration                      = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:duration"}
	PidNameCalendarExceptionDate                 = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:exdate"}
	PidNameCalendarExceptionRule                 = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:exrule"}
	PidNameCalendarGeoLatitude                   = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:geolatitude"}
	PidNameCalendarGeoLongitude                  = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:geolongitude"}
	PidNameCalendarInstanceType                  = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:instancetype"}
	PidNameCalendarIsOrganizer                   = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:isorganizer"}
	PidNameCalendarLastModified                  = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:lastmodified"}
	PidNameCalendarLocationUrl                   = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:locationurl"}
	PidNameCalendarMeetingStatus                 = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:meetingstatus"}
	PidNameCalendarMethod                        = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:method"}
	PidNameCalendarProductId                     = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:prodid"}
	PidNameCalendarRecurrenceIdRange             = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:recurrenceidrange"}
	PidNameCalendarReminderOffset                = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:reminderoffset"}
	PidNameCalendarResources                     = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:resources"}
	PidNameCalendarRsvp                          = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:rsvp"}
	PidNameCalendarSequence                      = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:sequence"}
	PidNameCalendarTimeZone                      = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:timezone"}
	PidNameCalendarTimeZoneId                    = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:timezoneid"}
	PidNameCalendarTransparent                   = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:transparent"}
	PidNameCalendarUid                           = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:uid"}
	PidNameCalendarVersion                       = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:version"}
	PidNameCategory                              = PropertyName{Set: PSPublicStrings, Name: "Category"}
	PidNameCharacterCount                        = PropertyName{Set: PSPublicStrings, Name: "CharCount"}
	PidNameComments                              = PropertyName{Set: PSPublicStrings, Name: "Comments"}
	PidNameCompany                               = PropertyName{Set: PSPublicStrings, Name: "Company"}
	PidNameContentBase                           = PropertyName{Set: PSInternetHeaders, Name: "Content-Base"}
	PidNameContentClass                          = PropertyName{Set: PSInternetHeaders, Name: "Content-Class"}
	PidNameContentType                           = PropertyName{Set: PSInternetHeaders, Name: "Content-Type"}
	PidNameCreateDateTimeReadOnly                = PropertyName{Set: PSPublicStrings, Name: "CreateDtmRo"}
	PidNameCrossReference                        = PropertyName{Set: PSInternetHeaders, Name: "Xref"}
	PidNameDavId                                 = PropertyName{Set: PSPublicStrings, Name: "DAV:id"}
	PidNameDavIsCollection                       = PropertyName{Set: PSPublicStrings, Name: "DAV:iscollection"}
	PidNameDavIsStructuredDocument               = PropertyName{Set: PSPublicStrings, Name: "DAV:isstructureddocument"}
	PidNameDavParentName                         = PropertyName{Set: PSPublicStrings, Name: "DAV:parentname"}
	PidNameDavUid                                = PropertyName{Set: PSPublicStrings, Name: "DAV:uid"}
	PidNameDocumentParts                         = PropertyName{Set: PSPublicStrings, Name: "DocParts"}
	PidNameEditTime                              = PropertyName{Set: PSPublicStrings, Name: "EditTime"}
	PidNameExchDataExpectedContentClass          = PropertyName{Set: PSPublicStrings, Name: "urn:schemas-microsoft-com:exch-data:expected-content-class"}
	PidNameExchDataSchemaCollectionReference     = PropertyName{Set: PSPublicStrings, Name: "urn:schemas-microsoft-com:exch-data:schema-collection-ref"}
	PidNameExchDatabaseSchema                    = PropertyName{Set: PSPublicStrings, Name: "urn:schemas-microsoft-com:exch-data:baseschema"}
	PidNameExchangeIntendedBusyStatus            = PropertyName{Set: PSPublicStrings, Name: "http://schemas.microsoft.com/exchange/intendedbusystatus"}
	PidNameExchangeJunkEmailMoveStamp            = PropertyName{Set: PSPublicStrings, Name: "http://schemas.microsoft.com/exchange/junkemailmovestamp"}
	PidNameExchangeModifyExceptionStructure      = PropertyName{Set: PSPublicStrings, Name: "http://schemas.microsoft.com/exchange/modifyexceptionstruct"}
	PidNameExchangeNoModifyExceptions            = PropertyName{Set: PSPublicStrings, Name: "http://schemas.microsoft.com/exchange/nomodifyexceptions"}
	PidNameExchangePatternEnd                    = PropertyName{Set: PSPublicStrings, Name: "http://schemas.microsoft.com/exchange/patternend"}
	PidNameExchangePatternStart                  = PropertyName{Set: PSPublicStrings, Name: "http://schemas.microsoft.com/exchange/patternstart"}
	PidNameExchangeReminderInterval              = PropertyName{Set: PSPublicStrings, Name: "http://schemas.microsoft.com/exchange/reminderinterval"}
	PidNameExtractedAddresses                    = PropertyName{Set: PSETIDXmlExtractedEntities, Name: "XmlExtractedAddresses"}
	PidNameExtractedContacts                     = PropertyName{Set: PSETIDXmlExtractedEntities, Name: "XmlExtractedContacts"}
	PidNameExtractedEmails                       = PropertyName{Set: PSETIDXmlExtractedEntities, Name: "XmlExtractedEmails"}
	PidNameExtractedMeetings                     = PropertyName{Set: PSETIDXmlExtractedEntities, Name: "XmlExtractedMeetings"}
	PidNameExtractedPhones                       = PropertyName{Set: PSETIDXmlExtractedEntities, Name: "XmlExtractedPhones"}
	PidNameExtractedTasks                        = PropertyName{Set: PSETIDXmlExtractedEntities, Name: "XmlExtractedTasks"}
	PidNameExtractedUrls                         = PropertyName{Set: PSETIDXmlExtractedEntities, Name: "XmlExtractedUrls"}
	PidNameFrom                                  = PropertyName{Set: PSInternetHeaders, Name: "From"}
	PidNameHeadingPairs                          = PropertyName{Set: PSPublicStrings, Name: "HeadingPairs"}
	PidNameHiddenCount                           = PropertyName{Set: PSPublicStrings, Name: "HiddenCount"}
	PidNameHttpmailCalendar                      = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:httpmail:calendar"}
	PidNameHttpmailHtmlDescription               = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:httpmail:htmldescription"}
	PidNameHttpmailSendMessage                   = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:httpmail:sendmsg"}
	PidNameICalendarRecurrenceDate               = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:rdate"}
	PidNameICalendarRecurrenceRule               = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:rrule"}
	PidNameInternetSubject                       = PropertyName{Set: PSInternetHeaders, Name: "Subject"}
	PidNameIsBirthdayContactWritable             = PropertyName{Set: PSETIDAddress, Name: "IsBirthdayContactWritable"}
	PidNameKeywords                              = PropertyName{Set: PSPublicStrings, Name: "Keywords"}
	PidNameLastAuthor                            = PropertyName{Set: PSPublicStrings, Name: "LastAuthor"}
	PidNameLastPrinted                           = PropertyName{Set: PSPublicStrings, Name: "LastPrinted"}
	PidNameLastSaveDateTime                      = PropertyName{Set: PSPublicStrings, Name: "LastSaveDtm"}
	PidNameLineCount                             = PropertyName{Set: PSPublicStrings, Name: "LineCount"}
	PidNameLinksDirty                            = PropertyName{Set: PSPublicStrings, Name: "LinksDirty"}
	PidNameLocationUrl                           = PropertyName{Set: PSPublicStrings, Name: "urn:schemas:calendar:locationurl"}
	PidNameMSIPLabels                            = PropertyName{Set: PSInternetHeaders, Name: "msip_labels"}
	PidNameManager                               = PropertyName{Set: PSPublicStrings, Name: "Manager"}
	PidNameMeetingDoNotForward                   = PropertyName{Set: PSPublicStrings, Name: "DoNotForward"}
	PidNameMultimediaClipCount                   = PropertyName{Set: PSPublicStrings, Name: "MMClipCount"}
	PidNameNoteCount                             = PropertyName{Set: PSPublicStrings, Name: "NoteCount"}
	PidNameOMSAccountGuid                        = PropertyName{Set: PSPublicStrings, Name: "OMSAccountGuid"}
	PidNameOMSMobileModel                        = PropertyName{Set: PSPublicStrings, Name: "OMSMobileModel"}
	PidNameOMSScheduleTime                       = PropertyName{Set: PSPublicStrings, Name: "OMSScheduleTime"}
	PidNameOMSServiceType                        = PropertyName{Set: PSPublicStrings, Name: "OMSServiceType"}
	PidNameOMSSourceType                         = PropertyName{Set: PSPublicStrings, Name: "OMSSourceType"}
	PidNamePageCount                             = PropertyName{Set: PSPublicStrings, Name: "PageCount"}
	PidNameParagraphCount                        = PropertyName{Set: PSPublicStrings, Name: "ParCount"}
	PidNamePhishingStamp                         = PropertyName{Set: PSPublicStrings, Name: "http://schemas.microsoft.com/outlook/phishingstamp"}
	PidNamePresentationFormat                    = PropertyName{Set: PSPublicStrings, Name: "PresFormat"}
	PidNameQuarantineOriginalSender              = PropertyName{Set: PSPublicStrings, Name: "quarantine-original-sender"}
	PidNameRevisionNumber                        = PropertyName{Set: PSPublicStrings, Name: "RevNumber"}
	PidNameRightsManagementLicense               = PropertyName{Set: PSPublicStrings, Name: "DRMLicense"}
	PidNameScale                                 = PropertyName{Set: PSPublicStrings, Name: "Scale"}
	PidNameSecurity                              = PropertyName{Set: PSPublicStrings, Name: "Security"}
	PidNameSlideCount                            = PropertyName{Set: PSPublicStrings, Name: "SlideCount"}
	PidNameSubject                               = PropertyName{Set: PSPublicStrings, Name: "Subject"}
	PidNameTemplate                              = PropertyName{Set: PSPublicStrings, Name: "Template"}
	PidNameThumbnail                             = PropertyName{Set: PSPublicStrings, Name: "Thumbnail"}
	PidNameTitle                                 = PropertyName{Set: PSPublicStrings, Name: "Title"}
	PidNameWordCount                             = PropertyName{Set: PSPublicStrings, Name: "WordCount"}
	PidNameXCallId                               = PropertyName{Set: PSInternetHeaders, Name: "X-CallID"}
	PidNameXFaxNumberOfPages                     = PropertyName{Set: PSInternetHeaders, Name: "X-FaxNumberOfPages"}
	PidNameXRequireProtectedPlayOnPhone          = PropertyName{Set: PSInternetHeaders, Name: "X-RequireProtectedPlayOnPhone"}
	PidNameXSenderTelephoneNumber                = PropertyName{Set: PSInternetHeaders, Name: "X-CallingTelephoneNumber"}
	PidNameXSharingBrowseUrl                     = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Browse-Url"}
	PidNameXSharingCapabilities                  = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Capabilities"}
	PidNameXSharingConfigUrl                     = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Config-Url"}
	PidNameXSharingExendedCaps                   = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Exended-Caps"}
	PidNameXSharingFlavor                        = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Flavor"}
	PidNameXSharingInstanceGuid                  = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Instance-Guid"}
	PidNameXSharingLocalType                     = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Local-Type"}
	PidNameXSharingProviderGuid                  = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Provider-Guid"}
	PidNameXSharingProviderName                  = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Provider-Name"}
	PidNameXSharingProviderUrl                   = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Provider-Url"}
	PidNameXSharingRemoteName                    = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Remote-Name"}
	PidNameXSharingRemotePath                    = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Remote-Path"}
	PidNameXSharingRemoteStoreUid                = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Remote-Store-Uid"}
	PidNameXSharingRemoteType                    = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Remote-Type"}
	PidNameXSharingRemoteUid                     = PropertyName{Set: PSInternetHeaders, Name: "X-Sharing-Remote-Uid"}
	PidNameXVoiceMessageAttachmentOrder          = PropertyName{Set: PSInternetHeaders, Name: "X-AttachmentOrder"}
	PidNameXVoiceMessageDuration                 = PropertyName{Set: PSInternetHeaders, Name: "X-VoiceMessageDuration"}
	PidNameXVoiceMessageSenderName               = PropertyName{Set: PSInternetHeaders, Name: "X-VoiceMessageSenderName"}
)

// setNames are the names of the property sets.
var setNames = []struct {
	name string
	set  GUID
}{
	{"PSETID_Address", PSETIDAddress},
	{"PSETID_Appointment", PSETIDAppointment},
	{"PSETID_Attachment", PSETIDAttachment},
	{"PSETID_CalendarAssistant", PSETIDCalendarAssistant},
	{"PSETID_Common", PSETIDCommon},
	{"PSETID_Log", PSETIDLog},
	{"PSETID_Meeting", PSETIDMeeting},
	{"PSETID_Note", PSETIDNote},
	{"PSETID_PostRss", PSETIDPostRss},
	{"PSETID_Sharing", PSETIDSharing},
	{"PSETID_Task", PSETIDTask},
	{"PSETID_UnifiedMessaging", PSETIDUnifiedMessaging},
	{"PSETID_XmlExtractedEntities", PSETIDXmlExtractedEntities},
	{"PS_INTERNET_HEADERS", PSInternetHeaders},
	{"PS_MAPI", PSMapi},
	{"PS_PUBLIC_STRINGS", PSPublicStrings},
}

// canonical lists every name with its key and declared type. A name preferred
// for a shared ID comes first.
var canonical = []PropertyInfo{
	{"PidTagTemplateData", PidTagTemplateData, TypeBinary},
	{"PidTagAlternateRecipientAllowed", PidTagAlternateRecipientAllowed, TypeBoolean},
	{"PidTagAutoForwardComment", PidTagAutoForwardComment, TypeUnicode},
	{"PidTagScriptData", PidTagScriptData, TypeBinary},
	{"PidTagAutoForwarded", PidTagAutoForwarded, TypeBoolean},
	{"PidTagDeferredDeliveryTime", PidTagDeferredDeliveryTime, TypeTime},
	{"PidTagDeliverTime", PidTagDeliverTime, TypeTime},
	{"PidTagExpiryTime", PidTagExpiryTime, TypeTime},
	{"PidTagImportance", PidTagImportance, TypeInt32},
	{"PidTagMessageClass", PidTagMessageClass, TypeUnicode},
	{"PidTagOriginatorDeliveryReportRequested", PidTagOriginatorDeliveryReportRequested, TypeBoolean},
	{"PidTagParentKey", PidTagParentKey, TypeBinary},
	{"PidTagPriority", PidTagPriority, TypeInt32},
	{"PidTagReadReceiptRequested", PidTagReadReceiptRequested, TypeBoolean},
	{"PidTagReceiptTime", PidTagReceiptTime, TypeTime},
	{"PidTagRecipientReassignmentProhibited", PidTagRecipientReassignmentProhibited, TypeBoolean},
	{"PidTagOriginalSensitivity", PidTagOriginalSensitivity, TypeInt32},
	{"PidTagReplyTime", PidTagReplyTime, TypeTime},
	{"PidTagReportTag", PidTagReportTag, TypeBinary},
	{"PidTagReportTime", PidTagReportTime, TypeTime},
	{"PidTagSensitivity", PidTagSensitivity, TypeInt32},
	{"PidTagSubject", PidTagSubject, TypeUnicode},
	{"PidTagClientSubmitTime", PidTagClientSubmitTime, TypeTime},
	{"PidTagReportName", PidTagReportName, TypeUnicode},
	{"PidTagSentRepresentingSearchKey", PidTagSentRepresentingSearchKey, TypeBinary},
	{"PidTagSubjectPrefix", PidTagSubjectPrefix, TypeUnicode},
	{"PidTagReceivedByEntryId", PidTagReceivedByEntryId, TypeBinary},
	{"PidTagReceivedByName", PidTagReceivedByName, TypeUnicode},
	{"PidTagSentRepresentingEntryId", PidTagSentRepresentingEntryId, TypeBinary},
	{"PidTagSentRepresentingName", PidTagSentRepresentingName, TypeUnicode},
	{"PidTagReceivedRepresentingEntryId", PidTagReceivedRepresentingEntryId, TypeBinary},
	{"PidTagReceivedRepresentingName", PidTagReceivedRepresentingName, TypeUnicode},
	{"PidTagReportEntryId", PidTagReportEntryId, TypeBinary},
	{"PidTagReadReceiptEntryId", PidTagReadReceiptEntryId, TypeBinary},
	{"PidTagMessageSubmissionId", PidTagMessageSubmissionId, TypeBinary},
	{"PidTagOriginalSubject", PidTagOriginalSubject, TypeUnicode},
	{"PidTagOriginalMessageClass", PidTagOriginalMessageClass, TypeUnicode},
	{"PidTagOriginalAuthorEntryId", PidTagOriginalAuthorEntryId, TypeBinary},
	{"PidTagOriginalAuthorName", PidTagOriginalAuthorName, TypeUnicode},
	{"PidTagOriginalSubmitTime", PidTagOriginalSubmitTime, TypeTime},
	{"PidTagReplyRecipientEntries", PidTagReplyRecipientEntries, TypeBinary},
	{"PidTagReplyRecipientNames", PidTagReplyRecipientNames, TypeUnicode},
	{"PidTagReceivedBySearchKey", PidTagReceivedBySearchKey, TypeBinary},
	{"PidTagReceivedRepresentingSearchKey", PidTagReceivedRepresentingSearchKey, TypeBinary},
	{"PidTagReadReceiptSearchKey", PidTagReadReceiptSearchKey, TypeBinary},
	{"PidTagReportSearchKey", PidTagReportSearchKey, TypeBinary},
	{"PidTagOriginalDeliveryTime", PidTagOriginalDeliveryTime, TypeTime},
	{"PidTagMessageToMe", PidTagMessageToMe, TypeBoolean},
	{"PidTagMessageCcMe", PidTagMessageCcMe, TypeBoolean},
	{"PidTagMessageRecipientMe", PidTagMessageRecipientMe, TypeBoolean},
	{"PidTagOriginalSenderName", PidTagOriginalSenderName, TypeUnicode},
	{"PidTagOriginalSenderEntryId", PidTagOriginalSenderEntryId, TypeBinary},
	{"PidTagOriginalSenderSearchKey", PidTagOriginalSenderSearchKey, TypeBinary},
	{"PidTagOriginalSentRepresentingName", PidTagOriginalSentRepresentingName, TypeUnicode},
	{"PidTagOriginalSentRepresentingEntryId", PidTagOriginalSentRepresentingEntryId, TypeBinary},
	{"PidTagOriginalSentRepresentingSearchKey", PidTagOriginalSentRepresentingSearchKey, TypeBinary},
	{"PidTagStartDate", PidTagStartDate, TypeTime},
	{"PidTagEndDate", PidTagEndDate, TypeTime},
	{"PidTagOwnerAppointmentId", PidTagOwnerAppointmentId, TypeInt32},
	{"PidTagResponseRequested", PidTagResponseRequested, TypeBoolean},
	{"PidTagSentRepresentingAddressType", PidTagSentRepresentingAddressType, TypeUnicode},
	{"PidTagSentRepresentingEmailAddress", PidTagSentRepresentingEmailAddress, TypeUnicode},
	{"PidTagOriginalSenderAddressType", PidTagOriginalSenderAddressType, TypeUnicode},
	{"PidTagOriginalSenderEmailAddress", PidTagOriginalSenderEmailAddress, TypeUnicode},
	{"PidTagOriginalSentRepresentingAddressType", PidTagOriginalSentRepresentingAddressType, TypeUnicode},
	{"PidTagOriginalSentRepresentingEmailAddress", PidTagOriginalSentRepresentingEmailAddress, TypeUnicode},
	{"PidTagConversationTopic", PidTagConversationTopic, TypeUnicode},
	{"PidTagConversationIndex", PidTagConversationIndex, TypeBinary},
	{"PidTagOriginalDisplayBcc", PidTagOriginalDisplayBcc, TypeUnicode},
	{"PidTagOriginalDisplayCc", PidTagOriginalDisplayCc, TypeUnicode},
	{"PidTagOriginalDisplayTo", PidTagOriginalDisplayTo, TypeUnicode},
	{"PidTagReceivedByAddressType", PidTagReceivedByAddressType, TypeUnicode},
	{"PidTagReceivedByEmailAddress", PidTagReceivedByEmailAddress, TypeUnicode},
	{"PidTagReceivedRepresentingAddressType", PidTagReceivedRepresentingAddressType, TypeUnicode},
	{"PidTagReceivedRepresentingEmailAddress", PidTagReceivedRepresentingEmailAddress, TypeUnicode},
	{"PidTagTransportMessageHeaders", PidTagTransportMessageHeaders, TypeUnicode},
	{"PidTagTnefCorrelationKey", PidTagTnefCorrelationKey, TypeBinary},
	{"PidTagReportDisposition", PidTagReportDisposition, TypeUnicode},
	{"PidTagReportDispositionMode", PidTagReportDispositionMode, TypeUnicode},
	{"PidTagAddressBookRoomCapacity", PidTagAddressBookRoomCapacity, TypeInt32},
	{"PidTagAddressBookRoomDescription", PidTagAddressBookRoomDescription, TypeUnicode},
	{"PidTagNonDeliveryReportReasonCode", PidTagNonDeliveryReportReasonCode, TypeInt32},
	{"PidTagNonDeliveryReportDiagCode", PidTagNonDeliveryReportDiagCode, TypeInt32},
	{"PidTagOriginatorNonDeliveryReportRequested", PidTagOriginatorNonDeliveryReportRequested, TypeBoolean},
	{"PidTagRecipientType", PidTagRecipientType, TypeInt32},
	{"PidTagReplyRequested", PidTagReplyRequested, TypeBoolean},
	{"PidTagSenderEntryId", PidTagSenderEntryId, TypeBinary},
	{"PidTagSenderName", PidTagSenderName, TypeUnicode},
	{"PidTagSupplementaryInfo", PidTagSupplementaryInfo, TypeUnicode},
	{"PidTagSenderSearchKey", PidTagSenderSearchKey, TypeBinary},
	{"PidTagSenderAddressType", PidTagSenderAddressType, TypeUnicode},
	{"PidTagSenderEmailAddress", PidTagSenderEmailAddress, TypeUnicode},
	{"PidTagNonDeliveryReportStatusCode", PidTagNonDeliveryReportStatusCode, TypeInt32},
	{"PidTagRemoteMessageTransferAgent", PidTagRemoteMessageTransferAgent, TypeUnicode},
	{"PidTagDeleteAfterSubmit", PidTagDeleteAfterSubmit, TypeBoolean},
	{"PidTagDisplayBcc", PidTagDisplayBcc, TypeUnicode},
	{"PidTagDisplayCc", PidTagDisplayCc, TypeUnicode},
	{"PidTagDisplayTo", PidTagDisplayTo, TypeUnicode},
	{"PidTagMessageDeliveryTime", PidTagMessageDeliveryTime, TypeTime},
	{"PidTagMessageFlags", PidTagMessageFlags, TypeInt32},
	{"PidTagMessageSize", PidTagMessageSize, TypeInt32},
	{"PidTagMessageSizeExtended", PidTagMessageSizeExtended, TypeInt64},
	{"PidTagParentEntryId", PidTagParentEntryId, TypeBinary},
	{"PidTagResponsibility", PidTagResponsibility, TypeBoolean},
	{"PidTagMessageRecipients", PidTagMessageRecipients, TypeObject},
	{"PidTagMessageAttachments", PidTagMessageAttachments, TypeObject},
	{"PidTagMessageStatus", PidTagMessageStatus, TypeInt32},
	{"PidTagHasAttachments", PidTagHasAttachments, TypeBoolean},
	{"PidTagNormalizedSubject", PidTagNormalizedSubject, TypeUnicode},
	{"PidTagRtfInSync", PidTagRtfInSync, TypeBoolean},
	{"PidTagAttachSize", PidTagAttachSize, TypeInt32},
	{"PidTagAttachNumber", PidTagAttachNumber, TypeInt32},
	{"PidTagPrimarySendAccount", PidTagPrimarySendAccount, TypeUnicode},
	{"PidTagNextSendAcct", PidTagNextSendAcct, TypeUnicode},
	{"PidTagToDoItemFlags", PidTagToDoItemFlags, TypeInt32},
	{"PidTagSwappedToDoStore", PidTagSwappedToDoStore, TypeBinary},
	{"PidTagSwappedToDoData", PidTagSwappedToDoData, TypeBinary},
	{"PidTagRead", PidTagRead, TypeBoolean},
	{"PidTagSecurityDescriptorAsXml", PidTagSecurityDescriptorAsXml, TypeUnicode},
	{"PidTagTrustSender", PidTagTrustSender, TypeInt32},
	{"PidTagExchangeNTSecurityDescriptor", PidTagExchangeNTSecurityDescriptor, TypeBinary},
	{"PidTagExtendedRuleMessageActions", PidTagExtendedRuleMessageActions, TypeBinary},
	{"PidTagExtendedRuleMessageCondition", PidTagExtendedRuleMessageCondition, TypeBinary},
	{"PidTagExtendedRuleSizeLimit", PidTagExtendedRuleSizeLimit, TypeInt32},
	{"PidTagAccess", PidTagAccess, TypeInt32},
	{"PidTagRowType", PidTagRowType, TypeInt32},
	{"PidTagInstanceKey", PidTagInstanceKey, TypeBinary},
	{"PidTagAccessLevel", PidTagAccessLevel, TypeInt32},
	{"PidTagMappingSignature", PidTagMappingSignature, TypeBinary},
	{"PidTagRecordKey", PidTagRecordKey, TypeBinary},
	{"PidTagStoreEntryId", PidTagStoreEntryId, TypeBinary},
	{"PidTagObjectType", PidTagObjectType, TypeInt32},
	{"PidTagEntryId", PidTagEntryId, TypeBinary},
	{"PidTagBody", PidTagBody, TypeUnicode},
	{"PidTagReportText", PidTagReportText, TypeUnicode},
	{"PidTagRtfCompressed", PidTagRtfCompressed, TypeBinary},
	{"PidTagHtml", PidTagHtml, TypeBinary},
	{"PidTagBodyHtml", PidTagBodyHtml, TypeUnicode},
	{"PidTagBodyContentLocation", PidTagBodyContentLocation, TypeUnicode},
	{"PidTagBodyContentId", PidTagBodyContentId, TypeUnicode},
	{"PidTagNativeBody", PidTagNativeBody, TypeInt32},
	{"PidTagInternetMessageId", PidTagInternetMessageId, TypeUnicode},
	{"PidTagInternetReferences", PidTagInternetReferences, TypeUnicode},
	{"PidTagInReplyToId", PidTagInReplyToId, TypeUnicode},
	{"PidTagListHelp", PidTagListHelp, TypeUnicode},
	{"PidTagListSubscribe", PidTagListSubscribe, TypeUnicode},
	{"PidTagListUnsubscribe", PidTagListUnsubscribe, TypeUnicode},
	{"PidTagOriginalMessageId", PidTagOriginalMessageId, TypeUnicode},
	{"PidTagIconIndex", PidTagIconIndex, TypeInt32},
	{"PidTagLastVerbExecuted", PidTagLastVerbExecuted, TypeInt32},
	{"PidTagLastVerbExecutionTime", PidTagLastVerbExecutionTime, TypeTime},
	{"PidTagFlagStatus", PidTagFlagStatus, TypeInt32},
	{"PidTagFlagCompleteTime", PidTagFlagCompleteTime, TypeTime},
	{"PidTagFollowupIcon", PidTagFollowupIcon, TypeInt32},
	{"PidTagBlockStatus", PidTagBlockStatus, TypeInt32},
	{"PidTagICalendarStartTime", PidTagICalendarStartTime, TypeTime},
	{"PidTagICalendarEndTime", PidTagICalendarEndTime, TypeTime},
	{"PidTagCdoRecurrenceid", PidTagCdoRecurrenceid, TypeTime},
	{"PidTagICalendarReminderNextTime", PidTagICalendarReminderNextTime, TypeTime},
	{"PidTagAttributeHidden", PidTagAttributeHidden, TypeBoolean},
	{"PidTagAttributeReadOnly", PidTagAttributeReadOnly, TypeBoolean},
	{"PidTagRowid", PidTagRowid, TypeInt32},
	{"PidTagDisplayName", PidTagDisplayName, TypeUnicode},
	{"PidTagAddressType", PidTagAddressType, TypeUnicode},
	{"PidTagEmailAddress", PidTagEmailAddress, TypeUnicode},
	{"PidTagComment", PidTagComment, TypeUnicode},
	{"PidTagDepth", PidTagDepth, TypeInt32},
	{"PidTagCreationTime", PidTagCreationTime, TypeTime},
	{"PidTagLastModificationTime", PidTagLastModificationTime, TypeTime},
	{"PidTagSearchKey", PidTagSearchKey, TypeBinary},
	{"PidTagTargetEntryId", PidTagTargetEntryId, TypeBinary},
	{"PidTagConversationId", PidTagConversationId, TypeBinary},
	{"PidTagConversationIndexTracking", PidTagConversationIndexTracking, TypeBoolean},
	{"PidTagArchiveTag", PidTagArchiveTag, TypeBinary},
	{"PidTagPolicyTag", PidTagPolicyTag, TypeBinary},
	{"PidTagRetentionPeriod", PidTagRetentionPeriod, TypeInt32},
	{"PidTagStartDateEtc", PidTagStartDateEtc, TypeBinary},
	{"PidTagRetentionDate", PidTagRetentionDate, TypeTime},
	{"PidTagRetentionFlags", PidTagRetentionFlags, TypeInt32},
	{"PidTagArchivePeriod", PidTagArchivePeriod, TypeInt32},
	{"PidTagArchiveDate", PidTagArchiveDate, TypeTime},
	{"PidTagStoreSupportMask", PidTagStoreSupportMask, TypeInt32},
	{"PidTagStoreState", PidTagStoreState, TypeInt32},
	{"PidTagIpmArchiveEntryId", PidTagIpmArchiveEntryId, TypeBinary},
	{"PidTagContainerFlags", PidTagContainerFlags, TypeInt32},
	{"PidTagFolderType", PidTagFolderType, TypeInt32},
	{"PidTagContentCount", PidTagContentCount, TypeInt32},
	{"PidTagContentUnreadCount", PidTagContentUnreadCount, TypeInt32},
	{"PidTagSelectable", PidTagSelectable, TypeBoolean},
	{"PidTagSubfolders", PidTagSubfolders, TypeBoolean},
	{"PidTagAnr", PidTagAnr, TypeUnicode},
	{"PidTagContainerHierarchy", PidTagContainerHierarchy, TypeObject},
	{"PidTagContainerContents", PidTagContainerContents, TypeObject},
	{"PidTagFolderAssociatedContents", PidTagFolderAssociatedContents, TypeObject},
	{"PidTagContainerClass", PidTagContainerClass, TypeUnicode},
	{"PidTagIpmAppointmentEntryId", PidTagIpmAppointmentEntryId, TypeBinary},
	{"PidTagIpmContactEntryId", PidTagIpmContactEntryId, TypeBinary},
	{"PidTagIpmJournalEntryId", PidTagIpmJournalEntryId, TypeBinary},
	{"PidTagIpmNoteEntryId", PidTagIpmNoteEntryId, TypeBinary},
	{"PidTagIpmTaskEntryId", PidTagIpmTaskEntryId, TypeBinary},
	{"PidTagRemindersOnlineEntryId", PidTagRemindersOnlineEntryId, TypeBinary},
	{"PidTagIpmDraftsEntryId", PidTagIpmDraftsEntryId, TypeBinary},
	{"PidTagAdditionalRenEntryIds", PidTagAdditionalRenEntryIds, TypeMulti | TypeBinary},
	{"PidTagAdditionalRenEntryIdsEx", PidTagAdditionalRenEntryIdsEx, TypeBinary},
	{"PidTagExtendedFolderFlags", PidTagExtendedFolderFlags, TypeBinary},
	{"PidTagOrdinalMost", PidTagOrdinalMost, TypeInt32},
	{"PidTagFreeBusyEntryIds", PidTagFreeBusyEntryIds, TypeMulti | TypeBinary},
	{"PidTagDefaultPostMessageClass", PidTagDefaultPostMessageClass, TypeUnicode},
	{"PidTagClientActivelyEditingUntil", PidTagClientActivelyEditingUntil, TypeUnspecified},
	{"PidTagAttachDataBinary", PidTagAttachDataBinary, TypeBinary},
	{"PidTagAttachDataObject", PidTagAttachDataObject, TypeObject},
	{"PidTagAttachEncoding", PidTagAttachEncoding, TypeBinary},
	{"PidTagAttachExtension", PidTagAttachExtension, TypeUnicode},
	{"PidTagAttachFilename", PidTagAttachFilename, TypeUnicode},
	{"PidTagAttachMethod", PidTagAttachMethod, TypeInt32},
	{"PidTagAttachLongFilename", PidTagAttachLongFilename, TypeUnicode},
	{"PidTagAttachPathname", PidTagAttachPathname, TypeUnicode},
	{"PidTagAttachRendering", PidTagAttachRendering, TypeBinary},
	{"PidTagAttachTag", PidTagAttachTag, TypeBinary},
	{"PidTagRenderingPosition", PidTagRenderingPosition, TypeInt32},
	{"PidTagAttachTransportName", PidTagAttachTransportName, TypeUnicode},
	{"PidTagAttachLongPathname", PidTagAttachLongPathname, TypeUnicode},
	{"PidTagAttachMimeTag", PidTagAttachMimeTag, TypeUnicode},
	{"PidTagAttachAdditionalInformation", PidTagAttachAdditionalInformation, TypeBinary},
	{"PidTagAttachContentBase", PidTagAttachContentBase, TypeUnicode},
	{"PidTagAttachContentId", PidTagAttachContentId, TypeUnicode},
	{"PidTagAttachContentLocation", PidTagAttachContentLocation, TypeUnicode},
	{"PidTagAttachFlags", PidTagAttachFlags, TypeInt32},
	{"PidTagAttachPayloadProviderGuidString", PidTagAttachPayloadProviderGuidString, TypeUnicode},
	{"PidTagAttachPayloadClass", PidTagAttachPayloadClass, TypeUnicode},
	{"PidTagTextAttachmentCharset", PidTagTextAttachmentCharset, TypeUnicode},
	{"PidTagDisplayType", PidTagDisplayType, TypeInt32},
	{"PidTagTemplateid", PidTagTemplateid, TypeBinary},
	{"PidTagDisplayTypeEx", PidTagDisplayTypeEx, TypeInt32},
	{"PidTagSmtpAddress", PidTagSmtpAddress, TypeUnicode},
	{"PidTagAddressBookDisplayNamePrintable", PidTagAddressBookDisplayNamePrintable, TypeUnicode},
	{"PidTagAccount", PidTagAccount, TypeUnicode},
	{"PidTagCallbackTelephoneNumber", PidTagCallbackTelephoneNumber, TypeUnicode},
	{"PidTagGeneration", PidTagGeneration, TypeUnicode},
	{"PidTagGivenName", PidTagGivenName, TypeUnicode},
	{"PidTagGovernmentIdNumber", PidTagGovernmentIdNumber, TypeUnicode},
	{"PidTagBusinessTelephoneNumber", PidTagBusinessTelephoneNumber, TypeUnicode},
	{"PidTagHomeTelephoneNumber", PidTagHomeTelephoneNumber, TypeUnicode},
	{"PidTagInitials", PidTagInitials, TypeUnicode},
	{"PidTagKeyword", PidTagKeyword, TypeUnicode},
	{"PidTagLanguage", PidTagLanguage, TypeUnicode},
	{"PidTagLocation", PidTagLocation, TypeUnicode},
	{"PidTagMessageHandlingSystemCommonName", PidTagMessageHandlingSystemCommonName, TypeUnicode},
	{"PidTagOrganizationalIdNumber", PidTagOrganizationalIdNumber, TypeUnicode},
	{"PidTagSurname", PidTagSurname, TypeUnicode},
	{"PidTagOriginalEntryId", PidTagOriginalEntryId, TypeBinary},
	{"PidTagPostalAddress", PidTagPostalAddress, TypeUnicode},
	{"PidTagCompanyName", PidTagCompanyName, TypeUnicode},
	{"PidTagTitle", PidTagTitle, TypeUnicode},
	{"PidTagDepartmentName", PidTagDepartmentName, TypeUnicode},
	{"PidTagOfficeLocation", PidTagOfficeLocation, TypeUnicode},
	{"PidTagPrimaryTelephoneNumber", PidTagPrimaryTelephoneNumber, TypeUnicode},
	{"PidTagBusiness2TelephoneNumber", PidTagBusiness2TelephoneNumber, TypeUnicode},
	{"PidTagBusiness2TelephoneNumbers", PidTagBusiness2TelephoneNumbers, TypeMulti | TypeUnicode},
	{"PidTagMobileTelephoneNumber", PidTagMobileTelephoneNumber, TypeUnicode},
	{"PidTagRadioTelephoneNumber", PidTagRadioTelephoneNumber, TypeUnicode},
	{"PidTagCarTelephoneNumber", PidTagCarTelephoneNumber, TypeUnicode},
	{"PidTagOtherTelephoneNumber", PidTagOtherTelephoneNumber, TypeUnicode},
	{"PidTagTransmittableDisplayName", PidTagTransmittableDisplayName, TypeUnicode},
	{"PidTagPagerTelephoneNumber", PidTagPagerTelephoneNumber, TypeUnicode},
	{"PidTagUserCertificate", PidTagUserCertificate, TypeBinary},
	{"PidTagPrimaryFaxNumber", PidTagPrimaryFaxNumber, TypeUnicode},
	{"PidTagBusinessFaxNumber", PidTagBusinessFaxNumber, TypeUnicode},
	{"PidTagHomeFaxNumber", PidTagHomeFaxNumber, TypeUnicode},
	{"PidTagCountry", PidTagCountry, TypeUnicode},
	{"PidTagLocality", PidTagLocality, TypeUnicode},
	{"PidTagStateOrProvince", PidTagStateOrProvince, TypeUnicode},
	{"PidTagStreetAddress", PidTagStreetAddress, TypeUnicode},
	{"PidTagPostalCode", PidTagPostalCode, TypeUnicode},
	{"PidTagPostOfficeBox", PidTagPostOfficeBox, TypeUnicode},
	{"PidTagTelexNumber", PidTagTelexNumber, TypeUnicode},
	{"PidTagIsdnNumber", PidTagIsdnNumber, TypeUnicode},
	{"PidTagAssistantTelephoneNumber", PidTagAssistantTelephoneNumber, TypeUnicode},
	{"PidTagHome2TelephoneNumber", PidTagHome2TelephoneNumber, TypeUnicode},
	{"PidTagHome2TelephoneNumbers", PidTagHome2TelephoneNumbers, TypeMulti | TypeUnicode},
	{"PidTagAssistant", PidTagAssistant, TypeUnicode},
	{"PidTagSendRichInfo", PidTagSendRichInfo, TypeBoolean},
	{"PidTagWeddingAnniversary", PidTagWeddingAnniversary, TypeTime},
	{"PidTagBirthday", PidTagBirthday, TypeTime},
	{"PidTagHobbies", PidTagHobbies, TypeUnicode},
	{"PidTagMiddleName", PidTagMiddleName, TypeUnicode},
	{"PidTagDisplayNamePrefix", PidTagDisplayNamePrefix, TypeUnicode},
	{"PidTagProfession", PidTagProfession, TypeUnicode},
	{"PidTagReferredByName", PidTagReferredByName, TypeUnicode},
	{"PidTagSpouseName", PidTagSpouseName, TypeUnicode},
	{"PidTagComputerNetworkName", PidTagComputerNetworkName, TypeUnicode},
	{"PidTagCustomerId", PidTagCustomerId, TypeUnicode},
	{"PidTagTelecommunicationsDeviceForDeafTelephoneNumber", PidTagTelecommunicationsDeviceForDeafTelephoneNumber, TypeUnicode},
	{"PidTagFtpSite", PidTagFtpSite, TypeUnicode},
	{"PidTagGender", PidTagGender, TypeInt16},
	{"PidTagManagerName", PidTagManagerName, TypeUnicode},
	{"PidTagNickname", PidTagNickname, TypeUnicode},
	{"PidTagPersonalHomePage", PidTagPersonalHomePage, TypeUnicode},
	{"PidTagBusinessHomePage", PidTagBusinessHomePage, TypeUnicode},
	{"PidTagCompanyMainTelephoneNumber", PidTagCompanyMainTelephoneNumber, TypeUnicode},
	{"PidTagChildrensNames", PidTagChildrensNames, TypeMulti | TypeUnicode},
	{"PidTagHomeAddressCity", PidTagHomeAddressCity, TypeUnicode},
	{"PidTagHomeAddressCountry", PidTagHomeAddressCountry, TypeUnicode},
	{"PidTagHomeAddressPostalCode", PidTagHomeAddressPostalCode, TypeUnicode},
	{"PidTagHomeAddressStateOrProvince", PidTagHomeAddressStateOrProvince, TypeUnicode},
	{"PidTagHomeAddressStreet", PidTagHomeAddressStreet, TypeUnicode},
	{"PidTagHomeAddressPostOfficeBox", PidTagHomeAddressPostOfficeBox, TypeUnicode},
	{"PidTagOtherAddressCity", PidTagOtherAddressCity, TypeUnicode},
	{"PidTagOtherAddressCountry", PidTagOtherAddressCountry, TypeUnicode},
	{"PidTagOtherAddressPostalCode", PidTagOtherAddressPostalCode, TypeUnicode},
	{"PidTagOtherAddressStateOrProvince", PidTagOtherAddressStateOrProvince, TypeUnicode},
	{"PidTagOtherAddressStreet", PidTagOtherAddressStreet, TypeUnicode},
	{"PidTagOtherAddressPostOfficeBox", PidTagOtherAddressPostOfficeBox, TypeUnicode},
	{"PidTagUserX509Certificate", PidTagUserX509Certificate, TypeMulti | TypeBinary},
	{"PidTagSendInternetEncoding", PidTagSendInternetEncoding, TypeInt32},
	{"PidTagInitialDetailsPane", PidTagInitialDetailsPane, TypeInt32},
	{"PidTagInternetCodepage", PidTagInternetCodepage, TypeInt32},
	{"PidTagAutoResponseSuppress", PidTagAutoResponseSuppress, TypeInt32},
	{"PidTagAccessControlListData", PidTagAccessControlListData, TypeBinary},
	{"PidTagDelegatedByRule", PidTagDelegatedByRule, TypeBoolean},
	{"PidTagResolveMethod", PidTagResolveMethod, TypeInt32},
	{"PidTagHasDeferredActionMessages", PidTagHasDeferredActionMessages, TypeBoolean},
	{"PidTagDeferredSendNumber", PidTagDeferredSendNumber, TypeInt32},
	{"PidTagDeferredSendUnits", PidTagDeferredSendUnits, TypeInt32},
	{"PidTagExpiryNumber", PidTagExpiryNumber, TypeInt32},
	{"PidTagExpiryUnits", PidTagExpiryUnits, TypeInt32},
	{"PidTagDeferredSendTime", PidTagDeferredSendTime, TypeTime},
	{"PidTagConflictEntryId", PidTagConflictEntryId, TypeBinary},
	{"PidTagMessageLocaleId", PidTagMessageLocaleId, TypeInt32},
	{"PidTagCreatorName", PidTagCreatorName, TypeUnicode},
	{"PidTagCreatorEntryId", PidTagCreatorEntryId, TypeBinary},
	{"PidTagLastModifierName", PidTagLastModifierName, TypeUnicode},
	{"PidTagLastModifierEntryId", PidTagLastModifierEntryId, TypeBinary},
	{"PidTagMessageCodepage", PidTagMessageCodepage, TypeInt32},
	{"PidTagSentRepresentingFlags", PidTagSentRepresentingFlags, TypeInt32},
	{"PidTagReadReceiptAddressType", PidTagReadReceiptAddressType, TypeUnicode},
	{"PidTagReadReceiptEmailAddress", PidTagReadReceiptEmailAddress, TypeUnicode},
	{"PidTagReadReceiptName", PidTagReadReceiptName, TypeUnicode},
	{"PidTagContentFilterSpamConfidenceLevel", PidTagContentFilterSpamConfidenceLevel, TypeInt32},
	{"PidTagSenderIdStatus", PidTagSenderIdStatus, TypeInt32},
	{"PidTagHierRev", PidTagHierRev, TypeTime},
	{"PidTagPurportedSenderDomain", PidTagPurportedSenderDomain, TypeUnicode},
	{"PidTagInternetMailOverrideFormat", PidTagInternetMailOverrideFormat, TypeInt32},
	{"PidTagMessageEditorFormat", PidTagMessageEditorFormat, TypeInt32},
	{"PidTagSenderSmtpAddress", PidTagSenderSmtpAddress, TypeUnicode},
	{"PidTagSentRepresentingSmtpAddress", PidTagSentRepresentingSmtpAddress, TypeUnicode},
	{"PidTagReadReceiptSmtpAddress", PidTagReadReceiptSmtpAddress, TypeUnicode},
	{"PidTagReceivedBySmtpAddress", PidTagReceivedBySmtpAddress, TypeUnicode},
	{"PidTagReceivedRepresentingSmtpAddress", PidTagReceivedRepresentingSmtpAddress, TypeUnicode},
	{"PidTagRecipientOrder", PidTagRecipientOrder, TypeInt32},
	{"PidTagRecipientProposed", PidTagRecipientProposed, TypeBoolean},
	{"PidTagRecipientProposedStartTime", PidTagRecipientProposedStartTime, TypeTime},
	{"PidTagRecipientProposedEndTime", PidTagRecipientProposedEndTime, TypeTime},
	{"PidTagRecipientDisplayName", PidTagRecipientDisplayName, TypeUnicode},
	{"PidTagRecipientEntryId", PidTagRecipientEntryId, TypeBinary},
	{"PidTagRecipientTrackStatusTime", PidTagRecipientTrackStatusTime, TypeTime},
	{"PidTagRecipientFlags", PidTagRecipientFlags, TypeInt32},
	{"PidTagRecipientTrackStatus", PidTagRecipientTrackStatus, TypeInt32},
	{"PidTagJunkIncludeContacts", PidTagJunkIncludeContacts, TypeInt32},
	{"PidTagJunkThreshold", PidTagJunkThreshold, TypeInt32},
	{"PidTagJunkPermanentlyDelete", PidTagJunkPermanentlyDelete, TypeInt32},
	{"PidTagJunkAddRecipientsToSafeSendersList", PidTagJunkAddRecipientsToSafeSendersList, TypeInt32},
	{"PidTagJunkPhishingEnableLinks", PidTagJunkPhishingEnableLinks, TypeBoolean},
	{"PidTagMimeSkeleton", PidTagMimeSkeleton, TypeBinary},
	{"PidTagReplyTemplateId", PidTagReplyTemplateId, TypeBinary},
	{"PidTagSourceKey", PidTagSourceKey, TypeBinary},
	{"PidTagParentSourceKey", PidTagParentSourceKey, TypeBinary},
	{"PidTagChangeKey", PidTagChangeKey, TypeBinary},
	{"PidTagPredecessorChangeList", PidTagPredecessorChangeList, TypeBinary},
	{"PidTagRuleMessageState", PidTagRuleMessageState, TypeInt32},
	{"PidTagRuleMessageUserFlags", PidTagRuleMessageUserFlags, TypeInt32},
	{"PidTagRuleMessageProvider", PidTagRuleMessageProvider, TypeUnicode},
	{"PidTagRuleMessageName", PidTagRuleMessageName, TypeUnicode},
	{"PidTagRuleMessageLevel", PidTagRuleMessageLevel, TypeInt32},
	{"PidTagRuleMessageProviderData", PidTagRuleMessageProviderData, TypeBinary},
	{"PidTagRuleMessageSequence", PidTagRuleMessageSequence, TypeInt32},
	{"PidTagUserEntryId", PidTagUserEntryId, TypeBinary},
	{"PidTagMailboxOwnerEntryId", PidTagMailboxOwnerEntryId, TypeBinary},
	{"PidTagMailboxOwnerName", PidTagMailboxOwnerName, TypeUnicode},
	{"PidTagOutOfOfficeState", PidTagOutOfOfficeState, TypeBoolean},
	{"PidTagSchedulePlusFreeBusyEntryId", PidTagSchedulePlusFreeBusyEntryId, TypeBinary},
	{"PidTagSerializedReplidGuidMap", PidTagSerializedReplidGuidMap, TypeBinary},
	{"PidTagRights", PidTagRights, TypeInt32},
	{"PidTagHasRules", PidTagHasRules, TypeBoolean},
	{"PidTagAddressBookEntryId", PidTagAddressBookEntryId, TypeBinary},
	{"PidTagHierarchyChangeNumber", PidTagHierarchyChangeNumber, TypeInt32},
	{"PidTagClientActions", PidTagClientActions, TypeBinary},
	{"PidTagDamOriginalEntryId", PidTagDamOriginalEntryId, TypeBinary},
	{"PidTagDamBackPatched", PidTagDamBackPatched, TypeBoolean},
	{"PidTagRuleError", PidTagRuleError, TypeInt32},
	{"PidTagRuleActionType", PidTagRuleActionType, TypeInt32},
	{"PidTagHasNamedProperties", PidTagHasNamedProperties, TypeBoolean},
	{"PidTagRuleActionNumber", PidTagRuleActionNumber, TypeInt32},
	{"PidTagRuleFolderEntryId", PidTagRuleFolderEntryId, TypeBinary},
	{"PidTagProhibitReceiveQuota", PidTagProhibitReceiveQuota, TypeInt32},
	{"PidTagInConflict", PidTagInConflict, TypeBoolean},
	{"PidTagMaximumSubmitMessageSize", PidTagMaximumSubmitMessageSize, TypeInt32},
	{"PidTagProhibitSendQuota", PidTagProhibitSendQuota, TypeInt32},
	{"PidTagMemberId", PidTagMemberId, TypeInt64},
	{"PidTagMemberName", PidTagMemberName, TypeUnicode},
	{"PidTagMemberRights", PidTagMemberRights, TypeInt32},
	{"PidTagRuleId", PidTagRuleId, TypeInt64},
	{"PidTagRuleIds", PidTagRuleIds, TypeBinary},
	{"PidTagRuleSequence", PidTagRuleSequence, TypeInt32},
	{"PidTagRuleState", PidTagRuleState, TypeInt32},
	{"PidTagRuleUserFlags", PidTagRuleUserFlags, TypeInt32},
	{"PidTagRuleCondition", PidTagRuleCondition, TypeRestriction},
	{"PidTagRuleActions", PidTagRuleActions, TypeRuleAction},
	{"PidTagRuleProvider", PidTagRuleProvider, TypeUnicode},
	{"PidTagRuleName", PidTagRuleName, TypeUnicode},
	{"PidTagRuleLevel", PidTagRuleLevel, TypeInt32},
	{"PidTagRuleProviderData", PidTagRuleProviderData, TypeBinary},
	{"PidTagDeletedOn", PidTagDeletedOn, TypeTime},
	{"PidTagLocaleId", PidTagLocaleId, TypeInt32},
	{"PidTagFolderFlags", PidTagFolderFlags, TypeInt32},
	{"PidTagCodePageId", PidTagCodePageId, TypeInt32},
	{"PidTagAddressBookManageDistributionList", PidTagAddressBookManageDistributionList, TypeObject},
	{"PidTagSortLocaleId", PidTagSortLocaleId, TypeInt32},
	{"PidTagLocalCommitTime", PidTagLocalCommitTime, TypeTime},
	{"PidTagLocalCommitTimeMax", PidTagLocalCommitTimeMax, TypeTime},
	{"PidTagDeletedCountTotal", PidTagDeletedCountTotal, TypeInt32},
	{"PidTagFlatUrlName", PidTagFlatUrlName, TypeUnicode},
	{"PidTagSentMailSvrEID", PidTagSentMailSvrEID, TypeServerID},
	{"PidTagDeferredActionMessageOriginalEntryId", PidTagDeferredActionMessageOriginalEntryId, TypeServerID},
	{"PidTagFolderId", PidTagFolderId, TypeInt64},
	{"PidTagParentFolderId", PidTagParentFolderId, TypeInt64},
	{"PidTagMid", PidTagMid, TypeInt64},
	{"PidTagInstID", PidTagInstID, TypeInt64},
	{"PidTagInstanceNum", PidTagInstanceNum, TypeInt32},
	{"PidTagAddressBookMessageId", PidTagAddressBookMessageId, TypeInt64},
	{"PidTagChangeNumber", PidTagChangeNumber, TypeInt64},
	{"PidTagAssociated", PidTagAssociated, TypeBoolean},
	{"PidTagOfflineAddressBookName", PidTagOfflineAddressBookName, TypeUnicode},
	{"PidTagOfflineAddressBookSequence", PidTagOfflineAddressBookSequence, TypeInt32},
	{"PidTagVoiceMessageDuration", PidTagVoiceMessageDuration, TypeInt32},
	{"PidTagOfflineAddressBookContainerGuid", PidTagOfflineAddressBookContainerGuid, TypeString8},
	{"PidTagRwRulesStream", PidTagRwRulesStream, TypeBinary},
	{"PidTagSenderTelephoneNumber", PidTagSenderTelephoneNumber, TypeUnicode},
	{"PidTagOfflineAddressBookMessageClass", PidTagOfflineAddressBookMessageClass, TypeInt32},
	{"PidTagVoiceMessageSenderName", PidTagVoiceMessageSenderName, TypeUnicode},
	{"PidTagFaxNumberOfPages", PidTagFaxNumberOfPages, TypeInt32},
	{"PidTagOfflineAddressBookDistinguishedName", PidTagOfflineAddressBookDistinguishedName, TypeString8},
	{"PidTagOfflineAddressBookTruncatedProperties", PidTagOfflineAddressBookTruncatedProperties, TypeMulti | TypeInt32},
	{"PidTagVoiceMessageAttachmentOrder", PidTagVoiceMessageAttachmentOrder, TypeUnicode},
	{"PidTagCallId", PidTagCallId, TypeUnicode},
	{"PidTagReportingMessageTransferAgent", PidTagReportingMessageTransferAgent, TypeUnicode},
	{"PidTagSearchFolderLastUsed", PidTagSearchFolderLastUsed, TypeInt32},
	{"PidTagSearchFolderExpiration", PidTagSearchFolderExpiration, TypeInt32},
	{"PidTagScheduleInfoResourceType", PidTagScheduleInfoResourceType, TypeInt32},
	{"PidTagSearchFolderTemplateId", PidTagSearchFolderTemplateId, TypeInt32},
	{"PidTagScheduleInfoDelegatorWantsCopy", PidTagScheduleInfoDelegatorWantsCopy, TypeBoolean},
	{"PidTagSearchFolderId", PidTagSearchFolderId, TypeBinary},
	{"PidTagWlinkGroupHeaderID", PidTagWlinkGroupHeaderID, TypeBinary},
	{"PidTagScheduleInfoDontMailDelegates", PidTagScheduleInfoDontMailDelegates, TypeBoolean},
	{"PidTagScheduleInfoDelegateNames", PidTagScheduleInfoDelegateNames, TypeMulti | TypeUnicode},
	{"PidTagSearchFolderRecreateInfo", PidTagSearchFolderRecreateInfo, TypeBinary},
	{"PidTagScheduleInfoDelegateEntryIds", PidTagScheduleInfoDelegateEntryIds, TypeMulti | TypeBinary},
	{"PidTagSearchFolderDefinition", PidTagSearchFolderDefinition, TypeBinary},
	{"PidTagGatewayNeedsToRefresh", PidTagGatewayNeedsToRefresh, TypeBoolean},
	{"PidTagSearchFolderStorageType", PidTagSearchFolderStorageType, TypeInt32},
	{"PidTagFreeBusyPublishStart", PidTagFreeBusyPublishStart, TypeInt32},
	{"PidTagSearchFolderTag", PidTagSearchFolderTag, TypeInt32},
	{"PidTagWlinkSaveStamp", PidTagWlinkSaveStamp, TypeInt32},
	{"PidTagFreeBusyPublishEnd", PidTagFreeBusyPublishEnd, TypeInt32},
	{"PidTagSearchFolderEfpFlags", PidTagSearchFolderEfpFlags, TypeInt32},
	{"PidTagFreeBusyMessageEmailAddress", PidTagFreeBusyMessageEmailAddress, TypeUnicode},
	{"PidTagWlinkType", PidTagWlinkType, TypeInt32},
	{"PidTagScheduleInfoDelegateNamesW", PidTagScheduleInfoDelegateNamesW, TypeMulti | TypeUnicode},
	{"PidTagWlinkFlags", PidTagWlinkFlags, TypeInt32},
	{"PidTagScheduleInfoDelegatorWantsInfo", PidTagScheduleInfoDelegatorWantsInfo, TypeBoolean},
	{"PidTagWlinkOrdinal", PidTagWlinkOrdinal, TypeBinary},
	{"PidTagWlinkEntryId", PidTagWlinkEntryId, TypeBinary},
	{"PidTagWlinkRecordKey", PidTagWlinkRecordKey, TypeBinary},
	{"PidTagWlinkStoreEntryId", PidTagWlinkStoreEntryId, TypeBinary},
	{"PidTagScheduleInfoMonthsMerged", PidTagScheduleInfoMonthsMerged, TypeMulti | TypeInt32},
	{"PidTagWlinkFolderType", PidTagWlinkFolderType, TypeBinary},
	{"PidTagScheduleInfoFreeBusyMerged", PidTagScheduleInfoFreeBusyMerged, TypeMulti | TypeBinary},
	{"PidTagWlinkGroupClsid", PidTagWlinkGroupClsid, TypeBinary},
	{"PidTagScheduleInfoMonthsTentative", PidTagScheduleInfoMonthsTentative, TypeMulti | TypeInt32},
	{"PidTagWlinkGroupName", PidTagWlinkGroupName, TypeUnicode},
	{"PidTagScheduleInfoFreeBusyTentative", PidTagScheduleInfoFreeBusyTentative, TypeMulti | TypeBinary},
	{"PidTagWlinkSection", PidTagWlinkSection, TypeInt32},
	{"PidTagScheduleInfoMonthsBusy", PidTagScheduleInfoMonthsBusy, TypeMulti | TypeInt32},
	{"PidTagWlinkCalendarColor", PidTagWlinkCalendarColor, TypeInt32},
	{"PidTagScheduleInfoFreeBusyBusy", PidTagScheduleInfoFreeBusyBusy, TypeMulti | TypeBinary},
	{"PidTagWlinkAddressBookEID", PidTagWlinkAddressBookEID, TypeBinary},
	{"PidTagScheduleInfoMonthsAway", PidTagScheduleInfoMonthsAway, TypeMulti | TypeInt32},
	{"PidTagScheduleInfoFreeBusyAway", PidTagScheduleInfoFreeBusyAway, TypeMulti | TypeBinary},
	{"PidTagFreeBusyRangeTimestamp", PidTagFreeBusyRangeTimestamp, TypeTime},
	{"PidTagFreeBusyCountMonths", PidTagFreeBusyCountMonths, TypeInt32},
	{"PidTagScheduleInfoAppointmentTombstone", PidTagScheduleInfoAppointmentTombstone, TypeBinary},
	{"PidTagDelegateFlags", PidTagDelegateFlags, TypeMulti | TypeInt32},
	{"PidTagScheduleInfoFreeBusy", PidTagScheduleInfoFreeBusy, TypeBinary},
	{"PidTagScheduleInfoAutoAcceptAppointments", PidTagScheduleInfoAutoAcceptAppointments, TypeBoolean},
	{"PidTagScheduleInfoDisallowRecurringAppts", PidTagScheduleInfoDisallowRecurringAppts, TypeBoolean},
	{"PidTagScheduleInfoDisallowOverlappingAppts", PidTagScheduleInfoDisallowOverlappingAppts, TypeBoolean},
	{"PidTagWlinkClientID", PidTagWlinkClientID, TypeBinary},
	{"PidTagWlinkAddressBookStoreEID", PidTagWlinkAddressBookStoreEID, TypeBinary},
	{"PidTagWlinkROGroupType", PidTagWlinkROGroupType, TypeInt32},
	{"PidTagViewDescriptorBinary", PidTagViewDescriptorBinary, TypeBinary},
	{"PidTagViewDescriptorStrings", PidTagViewDescriptorStrings, TypeUnicode},
	{"PidTagViewDescriptorName", PidTagViewDescriptorName, TypeUnicode},
	{"PidTagViewDescriptorVersion", PidTagViewDescriptorVersion, TypeInt32},
	{"PidTagRoamingDatatypes", PidTagRoamingDatatypes, TypeInt32},
	{"PidTagRoamingDictionary", PidTagRoamingDictionary, TypeBinary},
	{"PidTagRoamingXmlStream", PidTagRoamingXmlStream, TypeBinary},
	{"PidTagOscSyncEnabled", PidTagOscSyncEnabled, TypeBoolean},
	{"PidTagProcessed", PidTagProcessed, TypeBoolean},
	{"PidTagExceptionReplaceTime", PidTagExceptionReplaceTime, TypeTime},
	{"PidTagAttachmentLinkId", PidTagAttachmentLinkId, TypeInt32},
	{"PidTagExceptionStartTime", PidTagExceptionStartTime, TypeTime},
	{"PidTagExceptionEndTime", PidTagExceptionEndTime, TypeTime},
	{"PidTagAttachmentFlags", PidTagAttachmentFlags, TypeInt32},
	{"PidTagAttachmentHidden", PidTagAttachmentHidden, TypeBoolean},
	{"PidTagAttachmentContactPhoto", PidTagAttachmentContactPhoto, TypeBoolean},
	{"PidTagAddressBookFolderPathname", PidTagAddressBookFolderPathname, TypeUnicode},
	{"PidTagAddressBookManager", PidTagAddressBookManager, TypeObject},
	{"PidTagAddressBookManagerDistinguishedName", PidTagAddressBookManagerDistinguishedName, TypeUnicode},
	{"PidTagAddressBookHomeMessageDatabase", PidTagAddressBookHomeMessageDatabase, TypeString8},
	{"PidTagAddressBookIsMemberOfDistributionList", PidTagAddressBookIsMemberOfDistributionList, TypeString8},
	{"PidTagAddressBookMember", PidTagAddressBookMember, TypeObject},
	{"PidTagAddressBookOwner", PidTagAddressBookOwner, TypeObject},
	{"PidTagAddressBookReports", PidTagAddressBookReports, TypeObject},
	{"PidTagAddressBookProxyAddresses", PidTagAddressBookProxyAddresses, TypeMulti | TypeUnicode},
	{"PidTagAddressBookTargetAddress", PidTagAddressBookTargetAddress, TypeUnicode},
	{"PidTagAddressBookPublicDelegates", PidTagAddressBookPublicDelegates, TypeObject},
	{"PidTagAddressBookOwnerBackLink", PidTagAddressBookOwnerBackLink, TypeObject},
	{"PidTagAddressBookExtensionAttribute1", PidTagAddressBookExtensionAttribute1, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute2", PidTagAddressBookExtensionAttribute2, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute3", PidTagAddressBookExtensionAttribute3, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute4", PidTagAddressBookExtensionAttribute4, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute5", PidTagAddressBookExtensionAttribute5, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute6", PidTagAddressBookExtensionAttribute6, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute7", PidTagAddressBookExtensionAttribute7, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute8", PidTagAddressBookExtensionAttribute8, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute9", PidTagAddressBookExtensionAttribute9, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute10", PidTagAddressBookExtensionAttribute10, TypeUnicode},
	{"PidTagAddressBookObjectDistinguishedName", PidTagAddressBookObjectDistinguishedName, TypeUnicode},
	{"PidTagAddressBookDeliveryContentLength", PidTagAddressBookDeliveryContentLength, TypeInt32},
	{"PidTagAddressBookDistributionListMemberSubmitAccepted", PidTagAddressBookDistributionListMemberSubmitAccepted, TypeObject},
	{"PidTagAddressBookNetworkAddress", PidTagAddressBookNetworkAddress, TypeMulti | TypeUnicode},
	{"PidTagAddressBookExtensionAttribute11", PidTagAddressBookExtensionAttribute11, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute12", PidTagAddressBookExtensionAttribute12, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute13", PidTagAddressBookExtensionAttribute13, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute14", PidTagAddressBookExtensionAttribute14, TypeUnicode},
	{"PidTagAddressBookExtensionAttribute15", PidTagAddressBookExtensionAttribute15, TypeUnicode},
	{"PidTagAddressBookX509Certificate", PidTagAddressBookX509Certificate, TypeMulti | TypeBinary},
	{"PidTagAddressBookObjectGuid", PidTagAddressBookObjectGuid, TypeBinary},
	{"PidTagAddressBookPhoneticGivenName", PidTagAddressBookPhoneticGivenName, TypeUnicode},
	{"PidTagAddressBookPhoneticSurname", PidTagAddressBookPhoneticSurname, TypeUnicode},
	{"PidTagAddressBookPhoneticDepartmentName", PidTagAddressBookPhoneticDepartmentName, TypeUnicode},
	{"PidTagAddressBookPhoneticCompanyName", PidTagAddressBookPhoneticCompanyName, TypeUnicode},
	{"PidTagAddressBookPhoneticDisplayName", PidTagAddressBookPhoneticDisplayName, TypeUnicode},
	{"PidTagAddressBookDisplayTypeExtended", PidTagAddressBookDisplayTypeExtended, TypeInt32},
	{"PidTagAddressBookHierarchicalShowInDepartments", PidTagAddressBookHierarchicalShowInDepartments, TypeObject},
	{"PidTagAddressBookRoomContainers", PidTagAddressBookRoomContainers, TypeMulti | TypeUnicode},
	{"PidTagAddressBookHierarchicalDepartmentMembers", PidTagAddressBookHierarchicalDepartmentMembers, TypeObject},
	{"PidTagAddressBookHierarchicalRootDepartment", PidTagAddressBookHierarchicalRootDepartment, TypeString8},
	{"PidTagAddressBookHierarchicalParentDepartment", PidTagAddressBookHierarchicalParentDepartment, TypeObject},
	{"PidTagAddressBookHierarchicalChildDepartments", PidTagAddressBookHierarchicalChildDepartments, TypeObject},
	{"PidTagThumbnailPhoto", PidTagThumbnailPhoto, TypeBinary},
	{"PidTagAddressBookSeniorityIndex", PidTagAddressBookSeniorityIndex, TypeInt32},
	{"PidTagAddressBookOrganizationalUnitRootDistinguishedName", PidTagAddressBookOrganizationalUnitRootDistinguishedName, TypeUnicode},
	{"PidTagAddressBookSenderHintTranslations", PidTagAddressBookSenderHintTranslations, TypeMulti | TypeUnicode},
	{"PidTagAddressBookModerationEnabled", PidTagAddressBookModerationEnabled, TypeBoolean},
	{"PidTagSpokenName", PidTagSpokenName, TypeBinary},
	{"PidTagAddressBookAuthorizedSenders", PidTagAddressBookAuthorizedSenders, TypeObject},
	{"PidTagAddressBookUnauthorizedSenders", PidTagAddressBookUnauthorizedSenders, TypeObject},
	{"PidTagAddressBookDistributionListMemberSubmitRejected", PidTagAddressBookDistributionListMemberSubmitRejected, TypeObject},
	{"PidTagAddressBookDistributionListRejectMessagesFromDLMembers", PidTagAddressBookDistributionListRejectMessagesFromDLMembers, TypeObject},
	{"PidTagAddressBookHierarchicalIsHierarchicalGroup", PidTagAddressBookHierarchicalIsHierarchicalGroup, TypeBoolean},
	{"PidTagAddressBookDistributionListMemberCount", PidTagAddressBookDistributionListMemberCount, TypeInt32},
	{"PidTagAddressBookDistributionListExternalMemberCount", PidTagAddressBookDistributionListExternalMemberCount, TypeInt32},
	{"PidTagAddressBookIsMaster", PidTagAddressBookIsMaster, TypeBoolean},
	{"PidTagAddressBookParentEntryId", PidTagAddressBookParentEntryId, TypeBinary},
	{"PidTagAddressBookContainerId", PidTagAddressBookContainerId, TypeInt32},
	{"PidLidAddressBookProviderArrayType", PidLidAddressBookProviderArrayType, TypeInt32},
	{"PidLidAddressBookProviderEmailList", PidLidAddressBookProviderEmailList, TypeMulti | TypeInt32},
	{"PidLidAddressCountryCode", PidLidAddressCountryCode, TypeUnicode},
	{"PidLidAgingDontAgeMe", PidLidAgingDontAgeMe, TypeBoolean},
	{"PidLidAllAttendeesString", PidLidAllAttendeesString, TypeUnicode},
	{"PidLidAllowExternalCheck", PidLidAllowExternalCheck, TypeBoolean},
	{"PidLidAnniversaryEventEntryId", PidLidAnniversaryEventEntryId, TypeBinary},
	{"PidLidAppointmentAuxiliaryFlags", PidLidAppointmentAuxiliaryFlags, TypeInt32},
	{"PidLidAppointmentColor", PidLidAppointmentColor, TypeInt32},
	{"PidLidAppointmentCounterProposal", PidLidAppointmentCounterProposal, TypeBoolean},
	{"PidLidAppointmentDuration", PidLidAppointmentDuration, TypeInt32},
	{"PidLidAppointmentEndDate", PidLidAppointmentEndDate, TypeTime},
	{"PidLidAppointmentEndTime", PidLidAppointmentEndTime, TypeTime},
	{"PidLidAppointmentEndWhole", PidLidAppointmentEndWhole, TypeTime},
	{"PidLidAppointmentLastSequence", PidLidAppointmentLastSequence, TypeInt32},
	{"PidLidAppointmentMessageClass", PidLidAppointmentMessageClass, TypeUnicode},
	{"PidLidAppointmentNotAllowPropose", PidLidAppointmentNotAllowPropose, TypeBoolean},
	{"PidLidAppointmentProposalNumber", PidLidAppointmentProposalNumber, TypeInt32},
	{"PidLidAppointmentProposedDuration", PidLidAppointmentProposedDuration, TypeInt32},
	{"PidLidAppointmentProposedEndWhole", PidLidAppointmentProposedEndWhole, TypeTime},
	{"PidLidAppointmentProposedStartWhole", PidLidAppointmentProposedStartWhole, TypeTime},
	{"PidLidAppointmentRecur", PidLidAppointmentRecur, TypeBinary},
	{"PidLidAppointmentReplyName", PidLidAppointmentReplyName, TypeUnicode},
	{"PidLidAppointmentReplyTime", PidLidAppointmentReplyTime, TypeTime},
	{"PidLidAppointmentSequence", PidLidAppointmentSequence, TypeInt32},
	{"PidLidAppointmentSequenceTime", PidLidAppointmentSequenceTime, TypeTime},
	{"PidLidAppointmentStartDate", PidLidAppointmentStartDate, TypeTime},
	{"PidLidAppointmentStartTime", PidLidAppointmentStartTime, TypeTime},
	{"PidLidAppointmentStartWhole", PidLidAppointmentStartWhole, TypeTime},
	{"PidLidAppointmentStateFlags", PidLidAppointmentStateFlags, TypeInt32},
	{"PidLidAppointmentSubType", PidLidAppointmentSubType, TypeBoolean},
	{"PidLidAppointmentTimeZoneDefinitionEndDisplay", PidLidAppointmentTimeZoneDefinitionEndDisplay, TypeBinary},
	{"PidLidAppointmentTimeZoneDefinitionRecur", PidLidAppointmentTimeZoneDefinitionRecur, TypeBinary},
	{"PidLidAppointmentTimeZoneDefinitionStartDisplay", PidLidAppointmentTimeZoneDefinitionStartDisplay, TypeBinary},
	{"PidLidAppointmentUnsendableRecipients", PidLidAppointmentUnsendableRecipients, TypeBinary},
	{"PidLidAppointmentUpdateTime", PidLidAppointmentUpdateTime, TypeTime},
	{"PidLidAttendeeCriticalChange", PidLidAttendeeCriticalChange, TypeTime},
	{"PidLidAutoFillLocation", PidLidAutoFillLocation, TypeBoolean},
	{"PidLidAutoLog", PidLidAutoLog, TypeBoolean},
	{"PidLidAutoProcessState", PidLidAutoProcessState, TypeInt32},
	{"PidLidAutoStartCheck", PidLidAutoStartCheck, TypeBoolean},
	{"PidLidBilling", PidLidBilling, TypeUnicode},
	{"PidLidBirthdayEventEntryId", PidLidBirthdayEventEntryId, TypeBinary},
	{"PidLidBirthdayLocal", PidLidBirthdayLocal, TypeTime},
	{"PidLidBusinessCardCardPicture", PidLidBusinessCardCardPicture, TypeBinary},
	{"PidLidBusinessCardDisplayDefinition", PidLidBusinessCardDisplayDefinition, TypeBinary},
	{"PidLidBusyStatus", PidLidBusyStatus, TypeInt32},
	{"PidLidCalendarType", PidLidCalendarType, TypeInt32},
	{"PidLidCategories", PidLidCategories, TypeMulti | TypeUnicode},
	{"PidLidCcAttendeesString", PidLidCcAttendeesString, TypeUnicode},
	{"PidLidChangeHighlight", PidLidChangeHighlight, TypeInt32},
	{"PidLidClassification", PidLidClassification, TypeUnicode},
	{"PidLidClassificationDescription", PidLidClassificationDescription, TypeUnicode},
	{"PidLidClassificationGuid", PidLidClassificationGuid, TypeUnicode},
	{"PidLidClassificationKeep", PidLidClassificationKeep, TypeBoolean},
	{"PidLidClassified", PidLidClassified, TypeBoolean},
	{"PidLidCleanGlobalObjectId", PidLidCleanGlobalObjectId, TypeBinary},
	{"PidLidClientIntent", PidLidClientIntent, TypeInt32},
	{"PidLidClipEnd", PidLidClipEnd, TypeTime},
	{"PidLidClipStart", PidLidClipStart, TypeTime},
	{"PidLidCollaborateDoc", PidLidCollaborateDoc, TypeUnicode},
	{"PidLidCommonEnd", PidLidCommonEnd, TypeTime},
	{"PidLidCommonStart", PidLidCommonStart, TypeTime},
	{"PidLidCompanies", PidLidCompanies, TypeMulti | TypeUnicode},
	{"PidLidConferencingCheck", PidLidConferencingCheck, TypeBoolean},
	{"PidLidConferencingType", PidLidConferencingType, TypeInt32},
	{"PidLidContactCharacterSet", PidLidContactCharacterSet, TypeInt32},
	{"PidLidContactItemData", PidLidContactItemData, TypeMulti | TypeInt32},
	{"PidLidContactLinkEntry", PidLidContactLinkEntry, TypeBinary},
	{"PidLidContactLinkGlobalAddressListLinkId", PidLidContactLinkGlobalAddressListLinkId, TypeGUID},
	{"PidLidContactLinkGlobalAddressListLinkState", PidLidContactLinkGlobalAddressListLinkState, TypeInt32},
	{"PidLidContactLinkLinkRejectHistory", PidLidContactLinkLinkRejectHistory, TypeMulti | TypeBinary},
	{"PidLidContactLinkName", PidLidContactLinkName, TypeUnicode},
	{"PidLidContactLinkSMTPAddressCache", PidLidContactLinkSMTPAddressCache, TypeMulti | TypeUnicode},
	{"PidLidContactLinkSearchKey", PidLidContactLinkSearchKey, TypeBinary},
	{"PidLidContactLinkedGlobalAddressListEntryId", PidLidContactLinkedGlobalAddressListEntryId, TypeBinary},
	{"PidLidContactUserField1", PidLidContactUserField1, TypeUnicode},
	{"PidLidContactUserField2", PidLidContactUserField2, TypeUnicode},
	{"PidLidContactUserField3", PidLidContactUserField3, TypeUnicode},
	{"PidLidContactUserField4", PidLidContactUserField4, TypeUnicode},
	{"PidLidContacts", PidLidContacts, TypeMulti | TypeUnicode},
	{"PidLidConversationActionLastAppliedTime", PidLidConversationActionLastAppliedTime, TypeTime},
	{"PidLidConversationActionMaxDeliveryTime", PidLidConversationActionMaxDeliveryTime, TypeTime},
	{"PidLidConversationActionMoveFolderEid", PidLidConversationActionMoveFolderEid, TypeBinary},
	{"PidLidConversationActionMoveStoreEid", PidLidConversationActionMoveStoreEid, TypeBinary},
	{"PidLidConversationActionVersion", PidLidConversationActionVersion, TypeInt32},
	{"PidLidConversationProcessed", PidLidConversationProcessed, TypeInt32},
	{"PidLidCurrentVersion", PidLidCurrentVersion, TypeInt32},
	{"PidLidCurrentVersionName", PidLidCurrentVersionName, TypeUnicode},
	{"PidLidDayInterval", PidLidDayInterval, TypeInt16},
	{"PidLidDayOfMonth", PidLidDayOfMonth, TypeInt32},
	{"PidLidDelegateMail", PidLidDelegateMail, TypeBoolean},
	{"PidLidDepartment", PidLidDepartment, TypeUnicode},
	{"PidLidDirectory", PidLidDirectory, TypeUnicode},
	{"PidLidDistributionListChecksum", PidLidDistributionListChecksum, TypeInt32},
	{"PidLidDistributionListMembers", PidLidDistributionListMembers, TypeMulti | TypeBinary},
	{"PidLidDistributionListName", PidLidDistributionListName, TypeUnicode},
	{"PidLidDistributionListOneOffMembers", PidLidDistributionListOneOffMembers, TypeMulti | TypeBinary},
	{"PidLidDistributionListStream", PidLidDistributionListStream, TypeBinary},
	{"PidLidEmail1AddressType", PidLidEmail1AddressType, TypeUnicode},
	{"PidLidEmail1DisplayName", PidLidEmail1DisplayName, TypeUnicode},
	{"PidLidEmail1EmailAddress", PidLidEmail1EmailAddress, TypeUnicode},
	{"PidLidEmail1OriginalDisplayName", PidLidEmail1OriginalDisplayName, TypeUnicode},
	{"PidLidEmail1OriginalEntryId", PidLidEmail1OriginalEntryId, TypeBinary},
	{"PidLidEmail2AddressType", PidLidEmail2AddressType, TypeUnicode},
	{"PidLidEmail2DisplayName", PidLidEmail2DisplayName, TypeUnicode},
	{"PidLidEmail2EmailAddress", PidLidEmail2EmailAddress, TypeUnicode},
	{"PidLidEmail2OriginalDisplayName", PidLidEmail2OriginalDisplayName, TypeUnicode},
	{"PidLidEmail2OriginalEntryId", PidLidEmail2OriginalEntryId, TypeBinary},
	{"PidLidEmail3AddressType", PidLidEmail3AddressType, TypeUnicode},
	{"PidLidEmail3DisplayName", PidLidEmail3DisplayName, TypeUnicode},
	{"PidLidEmail3EmailAddress", PidLidEmail3EmailAddress, TypeUnicode},
	{"PidLidEmail3OriginalDisplayName", PidLidEmail3OriginalDisplayName, TypeUnicode},
	{"PidLidEmail3OriginalEntryId", PidLidEmail3OriginalEntryId, TypeBinary},
	{"PidLidEndRecurrenceDate", PidLidEndRecurrenceDate, TypeInt32},
	{"PidLidEndRecurrenceTime", PidLidEndRecurrenceTime, TypeInt32},
	{"PidLidExceptionReplaceTime", PidLidExceptionReplaceTime, TypeTime},
	{"PidLidFExceptionalAttendees", PidLidFExceptionalAttendees, TypeBoolean},
	{"PidLidFExceptionalBody", PidLidFExceptionalBody, TypeBoolean},
	{"PidLidFInvited", PidLidFInvited, TypeBoolean},
	{"PidLidFOthersAppointment", PidLidFOthersAppointment, TypeBoolean},
	{"PidLidFax1AddressType", PidLidFax1AddressType, TypeUnicode},
	{"PidLidFax1EmailAddress", PidLidFax1EmailAddress, TypeUnicode},
	{"PidLidFax1OriginalDisplayName", PidLidFax1OriginalDisplayName, TypeUnicode},
	{"PidLidFax1OriginalEntryId", PidLidFax1OriginalEntryId, TypeBinary},
	{"PidLidFax2AddressType", PidLidFax2AddressType, TypeUnicode},
	{"PidLidFax2EmailAddress", PidLidFax2EmailAddress, TypeUnicode},
	{"PidLidFax2OriginalDisplayName", PidLidFax2OriginalDisplayName, TypeUnicode},
	{"PidLidFax2OriginalEntryId", PidLidFax2OriginalEntryId, TypeBinary},
	{"PidLidFax3AddressType", PidLidFax3AddressType, TypeUnicode},
	{"PidLidFax3EmailAddress", PidLidFax3EmailAddress, TypeUnicode},
	{"PidLidFax3OriginalDisplayName", PidLidFax3OriginalDisplayName, TypeUnicode},
	{"PidLidFax3OriginalEntryId", PidLidFax3OriginalEntryId, TypeBinary},
	{"PidLidFileUnder", PidLidFileUnder, TypeUnicode},
	{"PidLidFileUnderId", PidLidFileUnderId, TypeInt32},
	{"PidLidFileUnderList", PidLidFileUnderList, TypeMulti | TypeInt32},
	{"PidLidFlagRequest", PidLidFlagRequest, TypeUnicode},
	{"PidLidFlagString", PidLidFlagString, TypeInt32},
	{"PidLidForwardInstance", PidLidForwardInstance, TypeBoolean},
	{"PidLidForwardNotificationRecipients", PidLidForwardNotificationRecipients, TypeBinary},
	{"PidLidFreeBusyLocation", PidLidFreeBusyLocation, TypeUnicode},
	{"PidLidGlobalObjectId", PidLidGlobalObjectId, TypeBinary},
	{"PidLidHasPicture", PidLidHasPicture, TypeBoolean},
	{"PidLidHomeAddress", PidLidHomeAddress, TypeUnicode},
	{"PidLidHomeAddressCountryCode", PidLidHomeAddressCountryCode, TypeUnicode},
	{"PidLidHtml", PidLidHtml, TypeUnicode},
	{"PidLidICalendarDayOfWeekMask", PidLidICalendarDayOfWeekMask, TypeInt32},
	{"PidLidInboundICalStream", PidLidInboundICalStream, TypeBinary},
	{"PidLidInfoPathFormName", PidLidInfoPathFormName, TypeUnicode},
	{"PidLidInstantMessagingAddress", PidLidInstantMessagingAddress, TypeUnicode},
	{"PidLidIntendedBusyStatus", PidLidIntendedBusyStatus, TypeInt32},
	{"PidLidInternetAccountName", PidLidInternetAccountName, TypeUnicode},
	{"PidLidInternetAccountStamp", PidLidInternetAccountStamp, TypeUnicode},
	{"PidLidIsContactLinked", PidLidIsContactLinked, TypeBoolean},
	{"PidLidIsException", PidLidIsException, TypeBoolean},
	{"PidLidIsRecurring", PidLidIsRecurring, TypeBoolean},
	{"PidLidIsSilent", PidLidIsSilent, TypeBoolean},
	{"PidLidLinkedTaskItems", PidLidLinkedTaskItems, TypeMulti | TypeBinary},
	{"PidLidLocation", PidLidLocation, TypeUnicode},
	{"PidLidLogDocumentPosted", PidLidLogDocumentPosted, TypeBoolean},
	{"PidLidLogDocumentPrinted", PidLidLogDocumentPrinted, TypeBoolean},
	{"PidLidLogDocumentRouted", PidLidLogDocumentRouted, TypeBoolean},
	{"PidLidLogDocumentSaved", PidLidLogDocumentSaved, TypeBoolean},
	{"PidLidLogDuration", PidLidLogDuration, TypeInt32},
	{"PidLidLogEnd", PidLidLogEnd, TypeTime},
	{"PidLidLogFlags", PidLidLogFlags, TypeInt32},
	{"PidLidLogStart", PidLidLogStart, TypeTime},
	{"PidLidLogType", PidLidLogType, TypeUnicode},
	{"PidLidLogTypeDesc", PidLidLogTypeDesc, TypeUnicode},
	{"PidLidMeetingType", PidLidMeetingType, TypeInt32},
	{"PidLidMeetingWorkspaceUrl", PidLidMeetingWorkspaceUrl, TypeUnicode},
	{"PidLidMonthInterval", PidLidMonthInterval, TypeInt16},
	{"PidLidMonthOfYear", PidLidMonthOfYear, TypeInt32},
	{"PidLidMonthOfYearMask", PidLidMonthOfYearMask, TypeInt32},
	{"PidLidNetShowUrl", PidLidNetShowUrl, TypeUnicode},
	{"PidLidNoEndDateFlag", PidLidNoEndDateFlag, TypeBoolean},
	{"PidLidNonSendBccTrackStatus", PidLidNonSendBccTrackStatus, TypeMulti | TypeInt32},
	{"PidLidNonSendCcTrackStatus", PidLidNonSendCcTrackStatus, TypeMulti | TypeInt32},
	{"PidLidNonSendToTrackStatus", PidLidNonSendToTrackStatus, TypeMulti | TypeInt32},
	{"PidLidNonSendableBcc", PidLidNonSendableBcc, TypeUnicode},
	{"PidLidNonSendableCc", PidLidNonSendableCc, TypeUnicode},
	{"PidLidNonSendableTo", PidLidNonSendableTo, TypeUnicode},
	{"PidLidNoteColor", PidLidNoteColor, TypeInt32},
	{"PidLidNoteHeight", PidLidNoteHeight, TypeInt32},
	{"PidLidNoteWidth", PidLidNoteWidth, TypeInt32},
	{"PidLidNoteX", PidLidNoteX, TypeInt32},
	{"PidLidNoteY", PidLidNoteY, TypeInt32},
	{"PidLidOccurrences", PidLidOccurrences, TypeInt32},
	{"PidLidOldLocation", PidLidOldLocation, TypeUnicode},
	{"PidLidOldRecurrenceType", PidLidOldRecurrenceType, TypeInt16},
	{"PidLidOldWhenEndWhole", PidLidOldWhenEndWhole, TypeTime},
	{"PidLidOldWhenStartWhole", PidLidOldWhenStartWhole, TypeTime},
	{"PidLidOnlinePassword", PidLidOnlinePassword, TypeUnicode},
	{"PidLidOptionalAttendees", PidLidOptionalAttendees, TypeUnicode},
	{"PidLidOrganizerAlias", PidLidOrganizerAlias, TypeUnicode},
	{"PidLidOriginalStoreEntryId", PidLidOriginalStoreEntryId, TypeBinary},
	{"PidLidOtherAddress", PidLidOtherAddress, TypeUnicode},
	{"PidLidOtherAddressCountryCode", PidLidOtherAddressCountryCode, TypeUnicode},
	{"PidLidOwnerCriticalChange", PidLidOwnerCriticalChange, TypeTime},
	{"PidLidOwnerName", PidLidOwnerName, TypeUnicode},
	{"PidLidPendingStateForSiteMailboxDocument", PidLidPendingStateForSiteMailboxDocument, TypeInt32},
	{"PidLidPercentComplete", PidLidPercentComplete, TypeFloat64},
	{"PidLidPostRssChannel", PidLidPostRssChannel, TypeUnicode},
	{"PidLidPostRssChannelLink", PidLidPostRssChannelLink, TypeUnicode},
	{"PidLidPostRssItemGuid", PidLidPostRssItemGuid, TypeUnicode},
	{"PidLidPostRssItemHash", PidLidPostRssItemHash, TypeInt32},
	{"PidLidPostRssItemLink", PidLidPostRssItemLink, TypeUnicode},
	{"PidLidPostRssItemXml", PidLidPostRssItemXml, TypeUnicode},
	{"PidLidPostRssSubscription", PidLidPostRssSubscription, TypeUnicode},
	{"PidLidPostalAddressId", PidLidPostalAddressId, TypeInt32},
	{"PidLidPrivate", PidLidPrivate, TypeBoolean},
	{"PidLidPromptSendUpdate", PidLidPromptSendUpdate, TypeBoolean},
	{"PidLidRecurrenceDuration", PidLidRecurrenceDuration, TypeInt32},
	{"PidLidRecurrencePattern", PidLidRecurrencePattern, TypeUnicode},
	{"PidLidRecurrenceType", PidLidRecurrenceType, TypeInt32},
	{"PidLidRecurring", PidLidRecurring, TypeBoolean},
	{"PidLidReferenceEntryId", PidLidReferenceEntryId, TypeBinary},
	{"PidLidReminderDelta", PidLidReminderDelta, TypeInt32},
	{"PidLidReminderFileParameter", PidLidReminderFileParameter, TypeUnicode},
	{"PidLidReminderOverride", PidLidReminderOverride, TypeBoolean},
	{"PidLidReminderPlaySound", PidLidReminderPlaySound, TypeBoolean},
	{"PidLidReminderSet", PidLidReminderSet, TypeBoolean},
	{"PidLidReminderSignalTime", PidLidReminderSignalTime, TypeTime},
	{"PidLidReminderTime", PidLidReminderTime, TypeTime},
	{"PidLidReminderTimeDate", PidLidReminderTimeDate, TypeTime},
	{"PidLidReminderTimeTime", PidLidReminderTimeTime, TypeTime},
	{"PidLidReminderType", PidLidReminderType, TypeInt32},
	{"PidLidRemoteStatus", PidLidRemoteStatus, TypeInt32},
	{"PidLidRequiredAttendees", PidLidRequiredAttendees, TypeUnicode},
	{"PidLidResourceAttendees", PidLidResourceAttendees, TypeUnicode},
	{"PidLidResponseStatus", PidLidResponseStatus, TypeInt32},
	{"PidLidServerProcessed", PidLidServerProcessed, TypeBoolean},
	{"PidLidServerProcessingActions", PidLidServerProcessingActions, TypeInt32},
	{"PidLidSharingAnonymity", PidLidSharingAnonymity, TypeInt32},
	{"PidLidSharingBindingEntryId", PidLidSharingBindingEntryId, TypeBinary},
	{"PidLidSharingBrowseUrl", PidLidSharingBrowseUrl, TypeUnicode},
	{"PidLidSharingCapabilities", PidLidSharingCapabilities, TypeInt32},
	{"PidLidSharingConfigurationUrl", PidLidSharingConfigurationUrl, TypeUnicode},
	{"PidLidSharingDataRangeEnd", PidLidSharingDataRangeEnd, TypeTime},
	{"PidLidSharingDataRangeStart", PidLidSharingDataRangeStart, TypeTime},
	{"PidLidSharingDetail", PidLidSharingDetail, TypeInt32},
	{"PidLidSharingExtensionXml", PidLidSharingExtensionXml, TypeUnicode},
	{"PidLidSharingFilter", PidLidSharingFilter, TypeBinary},
	{"PidLidSharingFlags", PidLidSharingFlags, TypeInt32},
	{"PidLidSharingFlavor", PidLidSharingFlavor, TypeInt32},
	{"PidLidSharingFolderEntryId", PidLidSharingFolderEntryId, TypeBinary},
	{"PidLidSharingIndexEntryId", PidLidSharingIndexEntryId, TypeBinary},
	{"PidLidSharingInitiatorEntryId", PidLidSharingInitiatorEntryId, TypeBinary},
	{"PidLidSharingInitiatorName", PidLidSharingInitiatorName, TypeUnicode},
	{"PidLidSharingInitiatorSmtp", PidLidSharingInitiatorSmtp, TypeUnicode},
	{"PidLidSharingInstanceGuid", PidLidSharingInstanceGuid, TypeBinary},
	{"PidLidSharingLastAutoSyncTime", PidLidSharingLastAutoSyncTime, TypeTime},
	{"PidLidSharingLastSyncTime", PidLidSharingLastSyncTime, TypeTime},
	{"PidLidSharingLocalComment", PidLidSharingLocalComment, TypeUnicode},
	{"PidLidSharingLocalLastModificationTime", PidLidSharingLocalLastModificationTime, TypeTime},
	{"PidLidSharingLocalName", PidLidSharingLocalName, TypeUnicode},
	{"PidLidSharingLocalPath", PidLidSharingLocalPath, TypeUnicode},
	{"PidLidSharingLocalStoreUid", PidLidSharingLocalStoreUid, TypeUnicode},
	{"PidLidSharingLocalType", PidLidSharingLocalType, TypeUnicode},
	{"PidLidSharingLocalUid", PidLidSharingLocalUid, TypeUnicode},
	{"PidLidSharingOriginalMessageEntryId", PidLidSharingOriginalMessageEntryId, TypeBinary},
	{"PidLidSharingParentBindingEntryId", PidLidSharingParentBindingEntryId, TypeBinary},
	{"PidLidSharingParticipants", PidLidSharingParticipants, TypeUnicode},
	{"PidLidSharingPermissions", PidLidSharingPermissions, TypeInt32},
	{"PidLidSharingProviderExtension", PidLidSharingProviderExtension, TypeUnicode},
	{"PidLidSharingProviderGuid", PidLidSharingProviderGuid, TypeBinary},
	{"PidLidSharingProviderName", PidLidSharingProviderName, TypeUnicode},
	{"PidLidSharingProviderUrl", PidLidSharingProviderUrl, TypeUnicode},
	{"PidLidSharingRangeEnd", PidLidSharingRangeEnd, TypeInt32},
	{"PidLidSharingRangeStart", PidLidSharingRangeStart, TypeInt32},
	{"PidLidSharingReciprocation", PidLidSharingReciprocation, TypeInt32},
	{"PidLidSharingRemoteByteSize", PidLidSharingRemoteByteSize, TypeInt32},
	{"PidLidSharingRemoteComment", PidLidSharingRemoteComment, TypeUnicode},
	{"PidLidSharingRemoteCrc", PidLidSharingRemoteCrc, TypeInt32},
	{"PidLidSharingRemoteLastModificationTime", PidLidSharingRemoteLastModificationTime, TypeTime},
	{"PidLidSharingRemoteMessageCount", PidLidSharingRemoteMessageCount, TypeInt32},
	{"PidLidSharingRemoteName", PidLidSharingRemoteName, TypeUnicode},
	{"PidLidSharingRemotePass", PidLidSharingRemotePass, TypeUnicode},
	{"PidLidSharingRemotePath", PidLidSharingRemotePath, TypeUnicode},
	{"PidLidSharingRemoteStoreUid", PidLidSharingRemoteStoreUid, TypeUnicode},
	{"PidLidSharingRemoteType", PidLidSharingRemoteType, TypeUnicode},
	{"PidLidSharingRemoteUid", PidLidSharingRemoteUid, TypeUnicode},
	{"PidLidSharingRemoteUser", PidLidSharingRemoteUser, TypeUnicode},
	{"PidLidSharingRemoteVersion", PidLidSharingRemoteVersion, TypeUnicode},
	{"PidLidSharingResponseTime", PidLidSharingResponseTime, TypeTime},
	{"PidLidSharingResponseType", PidLidSharingResponseType, TypeInt32},
	{"PidLidSharingRoamLog", PidLidSharingRoamLog, TypeInt32},
	{"PidLidSharingStart", PidLidSharingStart, TypeTime},
	{"PidLidSharingStatus", PidLidSharingStatus, TypeInt32},
	{"PidLidSharingStop", PidLidSharingStop, TypeTime},
	{"PidLidSharingSyncFlags", PidLidSharingSyncFlags, TypeInt32},
	{"PidLidSharingSyncInterval", PidLidSharingSyncInterval, TypeInt32},
	{"PidLidSharingTimeToLive", PidLidSharingTimeToLive, TypeInt32},
	{"PidLidSharingTimeToLiveAuto", PidLidSharingTimeToLiveAuto, TypeInt32},
	{"PidLidSharingWorkingHoursDays", PidLidSharingWorkingHoursDays, TypeInt32},
	{"PidLidSharingWorkingHoursEnd", PidLidSharingWorkingHoursEnd, TypeTime},
	{"PidLidSharingWorkingHoursStart", PidLidSharingWorkingHoursStart, TypeTime},
	{"PidLidSharingWorkingHoursTimeZone", PidLidSharingWorkingHoursTimeZone, TypeBinary},
	{"PidLidSideEffects", PidLidSideEffects, TypeInt32},
	{"PidLidSingleBodyICal", PidLidSingleBodyICal, TypeBoolean},
	{"PidLidSmartNoAttach", PidLidSmartNoAttach, TypeBoolean},
	{"PidLidSpamOriginalFolder", PidLidSpamOriginalFolder, TypeBinary},
	{"PidLidStartRecurrenceDate", PidLidStartRecurrenceDate, TypeInt32},
	{"PidLidStartRecurrenceTime", PidLidStartRecurrenceTime, TypeInt32},
	{"PidLidTaskAcceptanceState", PidLidTaskAcceptanceState, TypeInt32},
	{"PidLidTaskAccepted", PidLidTaskAccepted, TypeBoolean},
	{"PidLidTaskActualEffort", PidLidTaskActualEffort, TypeInt32},
	{"PidLidTaskAssigner", PidLidTaskAssigner, TypeUnicode},
	{"PidLidTaskAssigners", PidLidTaskAssigners, TypeBinary},
	{"PidLidTaskComplete", PidLidTaskComplete, TypeBoolean},
	{"PidLidTaskCustomFlags", PidLidTaskCustomFlags, TypeInt32},
	{"PidLidTaskDateCompleted", PidLidTaskDateCompleted, TypeTime},
	{"PidLidTaskDeadOccurrence", PidLidTaskDeadOccurrence, TypeBoolean},
	{"PidLidTaskDueDate", PidLidTaskDueDate, TypeTime},
	{"PidLidTaskEstimatedEffort", PidLidTaskEstimatedEffort, TypeInt32},
	{"PidLidTaskFCreator", PidLidTaskFCreator, TypeBoolean},
	{"PidLidTaskFFixOffline", PidLidTaskFFixOffline, TypeBoolean},
	{"PidLidTaskFRecurring", PidLidTaskFRecurring, TypeBoolean},
	{"PidLidTaskGlobalId", PidLidTaskGlobalId, TypeBinary},
	{"PidLidTaskHistory", PidLidTaskHistory, TypeInt32},
	{"PidLidTaskLastDelegate", PidLidTaskLastDelegate, TypeUnicode},
	{"PidLidTaskLastUpdate", PidLidTaskLastUpdate, TypeTime},
	{"PidLidTaskLastUser", PidLidTaskLastUser, TypeUnicode},
	{"PidLidTaskMode", PidLidTaskMode, TypeInt32},
	{"PidLidTaskMultipleRecipients", PidLidTaskMultipleRecipients, TypeInt32},
	{"PidLidTaskNoCompute", PidLidTaskNoCompute, TypeBoolean},
	{"PidLidTaskOrdinal", PidLidTaskOrdinal, TypeInt32},
	{"PidLidTaskOwner", PidLidTaskOwner, TypeUnicode},
	{"PidLidTaskOwnership", PidLidTaskOwnership, TypeInt32},
	{"PidLidTaskRecurrence", PidLidTaskRecurrence, TypeBinary},
	{"PidLidTaskResetReminder", PidLidTaskResetReminder, TypeBoolean},
	{"PidLidTaskRole", PidLidTaskRole, TypeUnicode},
	{"PidLidTaskStartDate", PidLidTaskStartDate, TypeTime},
	{"PidLidTaskState", PidLidTaskState, TypeInt32},
	{"PidLidTaskStatus", PidLidTaskStatus, TypeInt32},
	{"PidLidTaskStatusOnComplete", PidLidTaskStatusOnComplete, TypeBoolean},
	{"PidLidTaskUpdates", PidLidTaskUpdates, TypeBoolean},
	{"PidLidTaskVersion", PidLidTaskVersion, TypeInt32},
	{"PidLidTeamTask", PidLidTeamTask, TypeBoolean},
	{"PidLidTimeZone", PidLidTimeZone, TypeInt32},
	{"PidLidTimeZoneDescription", PidLidTimeZoneDescription, TypeUnicode},
	{"PidLidTimeZoneStruct", PidLidTimeZoneStruct, TypeBinary},
	{"PidLidToAttendeesString", PidLidToAttendeesString, TypeUnicode},
	{"PidLidToDoOrdinalDate", PidLidToDoOrdinalDate, TypeTime},
	{"PidLidToDoSubOrdinal", PidLidToDoSubOrdinal, TypeUnicode},
	{"PidLidToDoTitle", PidLidToDoTitle, TypeUnicode},
	{"PidLidUseTnef", PidLidUseTnef, TypeBoolean},
	{"PidLidValidFlagStringProof", PidLidValidFlagStringProof, TypeTime},
	{"PidLidVerbResponse", PidLidVerbResponse, TypeUnicode},
	{"PidLidVerbStream", PidLidVerbStream, TypeBinary},
	{"PidLidWeddingAnniversaryLocal", PidLidWeddingAnniversaryLocal, TypeTime},
	{"PidLidWeekInterval", PidLidWeekInterval, TypeInt16},
	{"PidLidWhere", PidLidWhere, TypeUnicode},
	{"PidLidWorkAddress", PidLidWorkAddress, TypeUnicode},
	{"PidLidWorkAddressCity", PidLidWorkAddressCity, TypeUnicode},
	{"PidLidWorkAddressCountry", PidLidWorkAddressCountry, TypeUnicode},
	{"PidLidWorkAddressCountryCode", PidLidWorkAddressCountryCode, TypeUnicode},
	{"PidLidWorkAddressPostOfficeBox", PidLidWorkAddressPostOfficeBox, TypeUnicode},
	{"PidLidWorkAddressPostalCode", PidLidWorkAddressPostalCode, TypeUnicode},
	{"PidLidWorkAddressState", PidLidWorkAddressState, TypeUnicode},
	{"PidLidWorkAddressStreet", PidLidWorkAddressStreet, TypeUnicode},
	{"PidLidYearInterval", PidLidYearInterval, TypeInt16},
	{"PidLidYomiCompanyName", PidLidYomiCompanyName, TypeUnicode},
	{"PidLidYomiFirstName", PidLidYomiFirstName, TypeUnicode},
	{"PidLidYomiLastName", PidLidYomiLastName, TypeUnicode},
	{"PidNameAcceptLanguage", PidNameAcceptLanguage, TypeUnicode},
	{"PidNameApplicationName", PidNameApplicationName, TypeUnicode},
	{"PidNameAttachmentMacContentType", PidNameAttachmentMacContentType, TypeUnicode},
	{"PidNameAttachmentMacInfo", PidNameAttachmentMacInfo, TypeBinary},
	{"PidNameAttachmentOriginalPermissionType", PidNameAttachmentOriginalPermissionType, TypeInt32},
	{"PidNameAttachmentPermissionType", PidNameAttachmentPermissionType, TypeInt32},
	{"PidNameAttachmentProviderType", PidNameAttachmentProviderType, TypeUnicode},
	{"PidNameAudioNotes", PidNameAudioNotes, TypeUnicode},
	{"PidNameAuthor", PidNameAuthor, TypeUnicode},
	{"PidNameAutomaticSpeechRecognitionData", PidNameAutomaticSpeechRecognitionData, TypeBinary},
	{"PidNameBirthdayContactAttributionDisplayName", PidNameBirthdayContactAttributionDisplayName, TypeUnicode},
	{"PidNameBirthdayContactEntryId", PidNameBirthdayContactEntryId, TypeBinary},
	{"PidNameBirthdayContactPersonGuid", PidNameBirthdayContactPersonGuid, TypeBinary},
	{"PidNameByteCount", PidNameByteCount, TypeInt32},
	{"PidNameCalendarAttendeeRole", PidNameCalendarAttendeeRole, TypeInt32},
	{"PidNameCalendarBusystatus", PidNameCalendarBusystatus, TypeUnicode},
	{"PidNameCalendarContact", PidNameCalendarContact, TypeUnicode},
	{"PidNameCalendarContactUrl", PidNameCalendarContactUrl, TypeUnicode},
	{"PidNameCalendarCreated", PidNameCalendarCreated, TypeTime},
	{"PidNameCalendarDescriptionUrl", PidNameCalendarDescriptionUrl, TypeUnicode},
	{"PidNameCalendarDuration", PidNameCalendarDuration, TypeInt32},
	{"PidNameCalendarExceptionDate", PidNameCalendarExceptionDate, TypeMulti | TypeTime},
	{"PidNameCalendarExceptionRule", PidNameCalendarExceptionRule, TypeMulti | TypeUnicode},
	{"PidNameCalendarGeoLatitude", PidNameCalendarGeoLatitude, TypeFloat64},
	{"PidNameCalendarGeoLongitude", PidNameCalendarGeoLongitude, TypeFloat64},
	{"PidNameCalendarInstanceType", PidNameCalendarInstanceType, TypeInt32},
	{"PidNameCalendarIsOrganizer", PidNameCalendarIsOrganizer, TypeBoolean},
	{"PidNameCalendarLastModified", PidNameCalendarLastModified, TypeTime},
	{"PidNameCalendarLocationUrl", PidNameCalendarLocationUrl, TypeUnicode},
	{"PidNameCalendarMeetingStatus", PidNameCalendarMeetingStatus, TypeUnicode},
	{"PidNameCalendarMethod", PidNameCalendarMethod, TypeUnicode},
	{"PidNameCalendarProductId", PidNameCalendarProductId, TypeUnicode},
	{"PidNameCalendarRecurrenceIdRange", PidNameCalendarRecurrenceIdRange, TypeUnicode},
	{"PidNameCalendarReminderOffset", PidNameCalendarReminderOffset, TypeInt32},
	{"PidNameCalendarResources", PidNameCalendarResources, TypeUnicode},
	{"PidNameCalendarRsvp", PidNameCalendarRsvp, TypeBoolean},
	{"PidNameCalendarSequence", PidNameCalendarSequence, TypeInt32},
	{"PidNameCalendarTimeZone", PidNameCalendarTimeZone, TypeUnicode},
	{"PidNameCalendarTimeZoneId", PidNameCalendarTimeZoneId, TypeInt32},
	{"PidNameCalendarTransparent", PidNameCalendarTransparent, TypeUnicode},
	{"PidNameCalendarUid", PidNameCalendarUid, TypeUnicode},
	{"PidNameCalendarVersion", PidNameCalendarVersion, TypeUnicode},
	{"PidNameCategory", PidNameCategory, TypeUnicode},
	{"PidNameCharacterCount", PidNameCharacterCount, TypeInt32},
	{"PidNameComments", PidNameComments, TypeUnicode},
	{"PidNameCompany", PidNameCompany, TypeUnicode},
	{"PidNameContentBase", PidNameContentBase, TypeUnicode},
	{"PidNameContentClass", PidNameContentClass, TypeUnicode},
	{"PidNameContentType", PidNameContentType, TypeUnicode},
	{"PidNameCreateDateTimeReadOnly", PidNameCreateDateTimeReadOnly, TypeTime},
	{"PidNameCrossReference", PidNameCrossReference, TypeUnicode},
	{"PidNameDavId", PidNameDavId, TypeUnicode},
	{"PidNameDavIsCollection", PidNameDavIsCollection, TypeBoolean},
	{"PidNameDavIsStructuredDocument", PidNameDavIsStructuredDocument, TypeBoolean},
	{"PidNameDavParentName", PidNameDavParentName, TypeUnicode},
	{"PidNameDavUid", PidNameDavUid, TypeUnicode},
	{"PidNameDocumentParts", PidNameDocumentParts, TypeMulti | TypeUnicode},
	{"PidNameEditTime", PidNameEditTime, TypeUnicode},
	{"PidNameExchDataExpectedContentClass", PidNameExchDataExpectedContentClass, TypeMulti | TypeUnicode},
	{"PidNameExchDataSchemaCollectionReference", PidNameExchDataSchemaCollectionReference, TypeUnicode},
	{"PidNameExchDatabaseSchema", PidNameExchDatabaseSchema, TypeMulti | TypeUnicode},
	{"PidNameExchangeIntendedBusyStatus", PidNameExchangeIntendedBusyStatus, TypeUnicode},
	{"PidNameExchangeJunkEmailMoveStamp", PidNameExchangeJunkEmailMoveStamp, TypeInt32},
	{"PidNameExchangeModifyExceptionStructure", PidNameExchangeModifyExceptionStructure, TypeBinary},
	{"PidNameExchangeNoModifyExceptions", PidNameExchangeNoModifyExceptions, TypeBoolean},
	{"PidNameExchangePatternEnd", PidNameExchangePatternEnd, TypeTime},
	{"PidNameExchangePatternStart", PidNameExchangePatternStart, TypeTime},
	{"PidNameExchangeReminderInterval", PidNameExchangeReminderInterval, TypeInt32},
	{"PidNameExtractedAddresses", PidNameExtractedAddresses, TypeUnicode},
	{"PidNameExtractedContacts", PidNameExtractedContacts, TypeUnicode},
	{"PidNameExtractedEmails", PidNameExtractedEmails, TypeUnicode},
	{"PidNameExtractedMeetings", PidNameExtractedMeetings, TypeUnicode},
	{"PidNameExtractedPhones", PidNameExtractedPhones, TypeUnicode},
	{"PidNameExtractedTasks", PidNameExtractedTasks, TypeUnicode},
	{"PidNameExtractedUrls", PidNameExtractedUrls, TypeUnicode},
	{"PidNameFrom", PidNameFrom, TypeUnicode},
	{"PidNameHeadingPairs", PidNameHeadingPairs, TypeBinary},
	{"PidNameHiddenCount", PidNameHiddenCount, TypeInt32},
	{"PidNameHttpmailCalendar", PidNameHttpmailCalendar, TypeUnicode},
	{"PidNameHttpmailHtmlDescription", PidNameHttpmailHtmlDescription, TypeUnicode},
	{"PidNameHttpmailSendMessage", PidNameHttpmailSendMessage, TypeUnicode},
	{"PidNameICalendarRecurrenceDate", PidNameICalendarRecurrenceDate, TypeMulti | TypeTime},
	{"PidNameICalendarRecurrenceRule", PidNameICalendarRecurrenceRule, TypeMulti | TypeUnicode},
	{"PidNameInternetSubject", PidNameInternetSubject, TypeUnicode},
	{"PidNameIsBirthdayContactWritable", PidNameIsBirthdayContactWritable, TypeBoolean},
	{"PidNameKeywords", PidNameKeywords, TypeMulti | TypeUnicode},
	{"PidNameLastAuthor", PidNameLastAuthor, TypeUnicode},
	{"PidNameLastPrinted", PidNameLastPrinted, TypeTime},
	{"PidNameLastSaveDateTime", PidNameLastSaveDateTime, TypeTime},
	{"PidNameLineCount", PidNameLineCount, TypeInt32},
	{"PidNameLinksDirty", PidNameLinksDirty, TypeBoolean},
	{"PidNameLocationUrl", PidNameLocationUrl, TypeUnicode},
	{"PidNameMSIPLabels", PidNameMSIPLabels, TypeUnicode},
	{"PidNameManager", PidNameManager, TypeUnicode},
	{"PidNameMeetingDoNotForward", PidNameMeetingDoNotForward, TypeBoolean},
	{"PidNameMultimediaClipCount", PidNameMultimediaClipCount, TypeInt32},
	{"PidNameNoteCount", PidNameNoteCount, TypeInt32},
	{"PidNameOMSAccountGuid", PidNameOMSAccountGuid, TypeUnicode},
	{"PidNameOMSMobileModel", PidNameOMSMobileModel, TypeUnicode},
	{"PidNameOMSScheduleTime", PidNameOMSScheduleTime, TypeTime},
	{"PidNameOMSServiceType", PidNameOMSServiceType, TypeInt32},
	{"PidNameOMSSourceType", PidNameOMSSourceType, TypeInt32},
	{"PidNamePageCount", PidNamePageCount, TypeInt32},
	{"PidNameParagraphCount", PidNameParagraphCount, TypeInt32},
	{"PidNamePhishingStamp", PidNamePhishingStamp, TypeInt32},
	{"PidNamePresentationFormat", PidNamePresentationFormat, TypeUnicode},
	{"PidNameQuarantineOriginalSender", PidNameQuarantineOriginalSender, TypeUnicode},
	{"PidNameRevisionNumber", PidNameRevisionNumber, TypeUnicode},
	{"PidNameRightsManagementLicense", PidNameRightsManagementLicense, TypeMulti | TypeBinary},
	{"PidNameScale", PidNameScale, TypeBoolean},
	{"PidNameSecurity", PidNameSecurity, TypeInt32},
	{"PidNameSlideCount", PidNameSlideCount, TypeInt32},
	{"PidNameSubject", PidNameSubject, TypeUnicode},
	{"PidNameTemplate", PidNameTemplate, TypeUnicode},
	{"PidNameThumbnail", PidNameThumbnail, TypeBinary},
	{"PidNameTitle", PidNameTitle, TypeUnicode},
	{"PidNameWordCount", PidNameWordCount, TypeInt32},
	{"PidNameXCallId", PidNameXCallId, TypeUnicode},
	{"PidNameXFaxNumberOfPages", PidNameXFaxNumberOfPages, TypeInt16},
	{"PidNameXRequireProtectedPlayOnPhone", PidNameXRequireProtectedPlayOnPhone, TypeBoolean},
	{"PidNameXSenderTelephoneNumber", PidNameXSenderTelephoneNumber, TypeUnicode},
	{"PidNameXSharingBrowseUrl", PidNameXSharingBrowseUrl, TypeUnicode},
	{"PidNameXSharingCapabilities", PidNameXSharingCapabilities, TypeUnicode},
	{"PidNameXSharingConfigUrl", PidNameXSharingConfigUrl, TypeUnicode},
	{"PidNameXSharingExendedCaps", PidNameXSharingExendedCaps, TypeUnicode},
	{"PidNameXSharingFlavor", PidNameXSharingFlavor, TypeUnicode},
	{"PidNameXSharingInstanceGuid", PidNameXSharingInstanceGuid, TypeUnicode},
	{"PidNameXSharingLocalType", PidNameXSharingLocalType, TypeUnicode},
	{"PidNameXSharingProviderGuid", PidNameXSharingProviderGuid, TypeUnicode},
	{"PidNameXSharingProviderName", PidNameXSharingProviderName, TypeUnicode},
	{"PidNameXSharingProviderUrl", PidNameXSharingProviderUrl, TypeUnicode},
	{"PidNameXSharingRemoteName", PidNameXSharingRemoteName, TypeUnicode},
	{"PidNameXSharingRemotePath", PidNameXSharingRemotePath, TypeUnicode},
	{"PidNameXSharingRemoteStoreUid", PidNameXSharingRemoteStoreUid, TypeUnicode},
	{"PidNameXSharingRemoteType", PidNameXSharingRemoteType, TypeUnicode},
	{"PidNameXSharingRemoteUid", PidNameXSharingRemoteUid, TypeUnicode},
	{"PidNameXVoiceMessageAttachmentOrder", PidNameXVoiceMessageAttachmentOrder, TypeUnicode},
	{"PidNameXVoiceMessageDuration", PidNameXVoiceMessageDuration, TypeInt16},
	{"PidNameXVoiceMessageSenderName", PidNameXVoiceMessageSenderName, TypeUnicode},
}
