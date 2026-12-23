package convert

import (
	"bytes"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/contact"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// ToVCard converts an Outlook contact or distribution list to a vCard by the
// rules of MS-OXVCARD section 2.1.3. An item of another class gives a file with
// no card, and the report says so.
//
// The card is version 3.0 unless [WithVCardVersion] says 4.0, which alone can
// hold the members of a distribution list. The other options are
// [WithoutPhoto] and [WithLimits]. An error means the item's attachments could
// not be read.
func ToVCard(m *mapi.Message, opts ...Option) (*contact.File, item.LossReport, error) {
	if err := m.Stale(); err != nil {
		return nil, nil, err
	}
	vc := &vcardWriter{c: newConfig(opts), used: keys()}
	out := contact.New()
	var err error
	list, isList := m.DistributionList()
	switch c, ok := m.Contact(); {
	case ok:
		err = vc.contact(out, m, c)
	case isList:
		err = vc.list(out, m, list)
	default:
		vc.r.property(mapi.PidTagMessageClass, "", item.LossDropped, CodeMessageClassNotCarried, "not a contact or distribution list")
	}
	if err != nil {
		return nil, nil, err
	}
	return out, vc.r.Report(), nil
}

type vcardWriter struct {
	c    *config
	r    reporter
	used keySet
	card *contact.Card
}

func (vc *vcardWriter) start(f *contact.File) error {
	card, err := f.Add(vc.c.vcardVersion)
	if err != nil {
		return err
	}
	vc.card = card
	return nil
}

func (vc *vcardWriter) line(name, value string, params ...string) {
	line(vc.card.Component, name, value, params...)
}

// typed writes a line with TYPE values.
func (vc *vcardWriter) typed(name, value string, types []string, preferred bool, params ...string) {
	four := vc.c.vcardVersion == contact.Version40
	if preferred && !four {
		types = append(types, "pref")
	}
	p, err := cl.NewProperty(name, value)
	if err != nil {
		return
	}
	for i := 0; i+1 < len(params); i += 2 {
		if params[i+1] != "" {
			_ = p.AddParam(cl.Param{Name: params[i], Values: []string{params[i+1]}})
		}
	}
	if len(types) > 0 {
		_ = p.AddParam(cl.Param{Name: "TYPE", Values: types})
	}
	if preferred && four {
		_ = p.AddParam(cl.Param{Name: "PREF", Values: []string{"1"}})
	}
	_ = vc.card.AddProperty(p)
}

func (vc *vcardWriter) text(name, value string) { text(vc.card.Component, name, value) }

// structured writes a value of several parts.
func structured(parts ...string) string {
	for i, p := range parts {
		parts[i] = cl.EscapeText(cleanText(p))
	}
	return strings.Join(parts, ";")
}

func (vc *vcardWriter) binary(name string, data []byte, kind, mediaType string) {
	encoded := base64.StdEncoding.EncodeToString(data)
	if vc.c.vcardVersion == contact.Version40 {
		vc.line(name, "data:"+mediaType+";base64,"+encoded)
		return
	}
	vc.line(name, encoded, "ENCODING", "b", "TYPE", kind)
}

// pictureType names the image formats a vCard photo may have.
func pictureType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "jpeg"
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return "gif"
	case len(data) > 26 && bytes.HasPrefix(data, []byte("BM")):
		return "bmp"
	}
	return ""
}

// contactDerived are properties that follow from those a card carries.
var contactDerived = keys(
	mapi.PidTagSubject, mapi.PidTagNormalizedSubject, mapi.PidTagSubjectPrefix, mapi.PidTagConversationTopic,
	mapi.PidLidFileUnder, mapi.PidLidFileUnderId, mapi.PidTagNativeBody, mapi.PidTagRtfInSync, mapi.PidTagInternetCodepage,
	mapi.PidLidHasPicture, mapi.PidTagPostalAddress, mapi.PidLidHomeAddress, mapi.PidLidWorkAddress, mapi.PidLidOtherAddress,
	mapi.PidLidAddressBookProviderEmailList, mapi.PidLidAddressBookProviderArrayType,
	mapi.PidLidEmail1DisplayName, mapi.PidLidEmail2DisplayName, mapi.PidLidEmail3DisplayName,
)

// mailingKeys is the copy of the mailing address, in the order of the parts of
// ADR.
var mailingKeys = [...]mapi.Key{mapi.PidTagPostOfficeBox, mapi.PidTagStreetAddress, mapi.PidTagLocality,
	mapi.PidTagStateOrProvince, mapi.PidTagPostalCode, mapi.PidTagCountry}

func (vc *vcardWriter) contact(f *contact.File, m *mapi.Message, c *mapi.Contact) error {
	if err := vc.start(f); err != nil {
		return err
	}
	four := vc.c.vcardVersion == contact.Version40
	used := vc.used
	used.add(mapi.PidTagMessageClass, mapi.PidTagDisplayName)

	// carry writes a text property that has a line of its own.
	carry := func(k mapi.Key, name, value string, params ...string) {
		if value == "" {
			return
		}
		used.add(k)
		if value = cleanText(value); value != "" {
			vc.line(name, cl.EscapeText(value), params...)
		}
	}

	name := c.DisplayName
	if name == "" {
		name, _ = m.String(mapi.PidTagNormalizedSubject)
	}
	if name == "" {
		var parts []string
		for _, p := range []string{c.NamePrefix, c.GivenName, c.MiddleName, c.Surname, c.NameSuffix} {
			if p != "" {
				parts = append(parts, p)
			}
		}
		name = strings.Join(parts, " ")
	}
	vc.line("FN", cl.EscapeText(cleanLine(name)))
	used.add(mapi.PidTagSurname, mapi.PidTagGivenName, mapi.PidTagMiddleName, mapi.PidTagDisplayNamePrefix, mapi.PidTagGeneration)
	vc.line("N", structured(c.Surname, c.GivenName, c.MiddleName, c.NamePrefix, c.NameSuffix))
	if c.Initials != "" {
		vc.r.property(mapi.PidTagInitials, "", item.LossDropped, CodeNoVCardMapping, "a vCard has no initials")
		used.add(mapi.PidTagInitials)
	}
	carry(mapi.PidTagNickname, "NICKNAME", c.Nickname)

	if c.Company != "" || c.Department != "" {
		used.add(mapi.PidTagCompanyName, mapi.PidTagDepartmentName)
		if c.Department == "" {
			vc.line("ORG", structured(c.Company))
		} else {
			vc.line("ORG", structured(c.Company, c.Department))
		}
	}
	carry(mapi.PidTagTitle, "TITLE", c.JobTitle)
	carry(mapi.PidTagProfession, "ROLE", c.Profession)
	carry(mapi.PidTagBody, "NOTE", c.Notes)
	if categories := c.Categories; len(categories) > 0 {
		used.add(mapi.PidNameKeywords)
		categoryLine(vc.card.Component, categories)
	}

	vc.addresses(m, c)
	vc.phones(c)
	vc.emails(c)

	date := func(name string, day time.Time, keys ...mapi.Key) {
		if day.IsZero() || day.Year() > 9999 || day.Year() < 1 {
			return
		}
		used.add(keys...)
		vc.line(name, day.Format("2006-01-02"))
	}
	date("BDAY", c.BirthDate, mapi.PidTagBirthday, mapi.PidLidBirthdayLocal)
	anniversary := "X-MS-ANNIVERSARY"
	if four {
		anniversary = "ANNIVERSARY"
	}
	date(anniversary, c.AnniversaryDate, mapi.PidTagWeddingAnniversary, mapi.PidLidWeddingAnniversaryLocal)

	carry(mapi.PidTagPersonalHomePage, "URL", c.PersonalHomePage, "TYPE", "home")
	carry(mapi.PidTagBusinessHomePage, "URL", c.BusinessHomePage, "TYPE", "work")
	carry(mapi.PidLidFreeBusyLocation, "FBURL", c.FreeBusyURL)
	if len(c.Children) > 0 {
		used.add(mapi.PidTagChildrensNames)
		for _, child := range c.Children {
			vc.text("X-MS-CHILD", child)
		}
	}
	for i, k := range []mapi.Key{mapi.PidLidContactUserField1, mapi.PidLidContactUserField2, mapi.PidLidContactUserField3, mapi.PidLidContactUserField4} {
		if c.UserFields[i] != "" && i > 0 && c.UserFields[i-1] == "" {
			vc.r.property(k, "", item.LossApproximated, CodeUserFieldSlotChanged, "a vCard keeps the order of the fields, not their numbers")
		}
		carry(k, "X-MS-TEXT", c.UserFields[i])
	}
	carry(mapi.PidLidInstantMessagingAddress, "X-MS-IMADDRESS", c.InstantMessagingAddress)
	carry(mapi.PidTagSpouseName, "X-MS-SPOUSE", c.Spouse, "TYPE", "N")
	carry(mapi.PidTagManagerName, "X-MS-MANAGER", c.Manager, "TYPE", "N")
	carry(mapi.PidTagAssistant, "X-MS-ASSISTANT", c.Assistant, "TYPE", "N")
	carry(mapi.PidTagHobbies, "X-MS-INTERESTS", c.Hobbies)
	if id, ok := m.Int32(mapi.PidLidPostalAddressId); ok {
		used.add(mapi.PidLidPostalAddressId)
		if id >= 1 && id <= 3 {
			vc.line("X-MS-OL-DEFAULT-POSTAL-ADDRESS", strconv.Itoa(int(id)))
		} else {
			vc.r.property(mapi.PidLidPostalAddressId, "", item.LossInternal, CodeDefaultValueNotWritten, "there is no mailing address")
		}
	}

	if c.Gender != mapi.GenderUnspecified {
		used.add(mapi.PidTagGender)
		if four {
			vc.line("GENDER", map[mapi.Gender]string{mapi.GenderFemale: "F", mapi.GenderMale: "M"}[c.Gender])
		} else {
			vc.r.property(mapi.PidTagGender, "", item.LossDropped, CodeNotInThisVersion, "vCard 3.0 has no GENDER")
		}
	}
	if s, ok := m.Int32(mapi.PidTagSensitivity); ok {
		used.add(mapi.PidTagSensitivity)
		switch {
		case four:
			if s != 0 {
				vc.r.property(mapi.PidTagSensitivity, "", item.LossDropped, CodeNotInThisVersion, "vCard 4.0 has no CLASS")
			}
		case s >= 0 && int(s) < len(classes):
			vc.line("CLASS", classes[s])
		}
	}
	for _, cert := range c.Certificates {
		used.add(mapi.PidTagUserX509Certificate)
		vc.binary("KEY", cert, "X509", "application/pkix-cert")
	}
	if t, ok := m.Time(mapi.PidTagLastModificationTime); ok && t.Year() <= 9999 {
		used.add(mapi.PidTagLastModificationTime)
		vc.line("REV", t.UTC().Format("2006-01-02T15:04:05Z"))
	}

	if err := vc.attachments(m, c.Photo); err != nil {
		return err
	}
	vc.sweep(m)
	return nil
}

// sweep reports what of the item has no line in the card. A property with an
// empty value says no more than an absent one.
func (vc *vcardWriter) sweep(m *mapi.Message) {
	for p := range m.Props.All() {
		k := p.Key()
		if vc.used[k] || contactDerived[k] || bookkeeping[k] {
			continue
		}
		if s, ok := m.String(k); ok && s == "" {
			vc.used.add(k)
			vc.r.property(k, "", item.LossInternal, CodeEmptyValueNotWritten, "the value is empty")
		}
	}
	vc.r.sweep(&m.Object, "", vc.used, contactDerived, CodeNoVCardMapping)
}

func (vc *vcardWriter) addresses(m *mapi.Message, c *mapi.Contact) {
	for _, a := range []struct {
		kind  mapi.AddressKind
		value *mapi.PostalAddress
		types string
		keys  [7]mapi.Key
	}{
		{mapi.AddressBusiness, &c.Business, "work", [7]mapi.Key{mapi.PidLidWorkAddressPostOfficeBox, mapi.PidLidWorkAddressStreet,
			mapi.PidLidWorkAddressCity, mapi.PidLidWorkAddressState, mapi.PidLidWorkAddressPostalCode, mapi.PidLidWorkAddressCountry, mapi.PidLidWorkAddress}},
		{mapi.AddressHome, &c.Home, "home", [7]mapi.Key{mapi.PidTagHomeAddressPostOfficeBox, mapi.PidTagHomeAddressStreet,
			mapi.PidTagHomeAddressCity, mapi.PidTagHomeAddressStateOrProvince, mapi.PidTagHomeAddressPostalCode, mapi.PidTagHomeAddressCountry, mapi.PidLidHomeAddress}},
		{mapi.AddressOther, &c.Other, "postal", [7]mapi.Key{mapi.PidTagOtherAddressPostOfficeBox, mapi.PidTagOtherAddressStreet,
			mapi.PidTagOtherAddressCity, mapi.PidTagOtherAddressStateOrProvince, mapi.PidTagOtherAddressPostalCode, mapi.PidTagOtherAddressCountry, mapi.PidLidOtherAddress}},
	} {
		v := *a.value
		parts := []string{v.PostOfficeBox, "", v.Street, v.City, v.State, v.PostalCode, v.Country}
		if v.PostOfficeBox+v.Street+v.City+v.State+v.PostalCode+v.Country == "" {
			continue
		}
		vc.used.add(a.keys[:6]...)
		preferred := c.MailingKind == a.kind
		if preferred {
			// The copy of the mailing address is carried when it agrees.
			for i, want := range []string{v.PostOfficeBox, v.Street, v.City, v.State, v.PostalCode, v.Country} {
				if s, ok := m.String(mailingKeys[i]); ok && s == want {
					vc.used.add(mailingKeys[i])
				}
			}
		}
		vc.typed("ADR", structured(parts...), []string{a.types}, preferred)
		if v.Formatted != "" && vc.c.vcardVersion != contact.Version40 {
			vc.used.add(a.keys[6])
			vc.typed("LABEL", cl.EscapeText(cleanText(v.Formatted)), []string{a.types}, false)
		}
	}
}

func (vc *vcardWriter) phones(c *mapi.Contact) {
	ids := map[mapi.PhoneKind]mapi.Key{}
	for _, p := range phoneForms {
		ids[p.kind] = p.id
	}
	has := map[mapi.PhoneKind]bool{}
	for _, p := range c.Phones {
		has[p.Kind] = true
	}
	for _, p := range c.Phones {
		i := int(p.Kind) - 1
		if i < 0 || i >= len(phoneForms) {
			continue
		}
		form := phoneForms[i]
		number := cl.EscapeText(cleanLine(p.Number))
		vc.used.add(form.id)
		if p.Kind == mapi.PhoneBusiness2 && !has[mapi.PhoneBusiness] || p.Kind == mapi.PhoneHome2 && !has[mapi.PhoneHome] {
			vc.r.property(form.id, "", item.LossApproximated, CodePhoneSlotChanged, "a vCard has no order of numbers: it comes back as the first")
		}
		switch {
		case form.extension != "":
			vc.typed("X-MS-TEL", number, []string{form.extension}, false)
		case p.Kind == mapi.PhoneTelex:
			vc.typed("EMAIL", number, []string{"tlx"}, false)
		default:
			var types []string
			if form.types != "" {
				types = strings.Split(form.types, ",")
			}
			vc.typed("TEL", number, types, p.Kind == mapi.PhonePrimary)
		}
	}
}

// phoneForms says how each telephone number is written, in the order of
// mapi.PhoneKind.
var phoneForms = [...]struct {
	kind             mapi.PhoneKind
	id               mapi.ID
	types, extension string
}{
	{mapi.PhoneBusiness, mapi.PidTagBusinessTelephoneNumber, "work", ""},
	{mapi.PhoneBusiness2, mapi.PidTagBusiness2TelephoneNumber, "work", ""},
	{mapi.PhoneHome, mapi.PidTagHomeTelephoneNumber, "home", ""},
	{mapi.PhoneHome2, mapi.PidTagHome2TelephoneNumber, "home", ""},
	{mapi.PhoneMobile, mapi.PidTagMobileTelephoneNumber, "cell", ""},
	{mapi.PhoneCar, mapi.PidTagCarTelephoneNumber, "car", ""},
	{mapi.PhonePager, mapi.PidTagPagerTelephoneNumber, "pager", ""},
	{mapi.PhoneRadio, mapi.PidTagRadioTelephoneNumber, "", "radio"},
	{mapi.PhonePrimary, mapi.PidTagPrimaryTelephoneNumber, "", ""},
	{mapi.PhoneOther, mapi.PidTagOtherTelephoneNumber, "msg", ""},
	{mapi.PhoneCompany, mapi.PidTagCompanyMainTelephoneNumber, "", "company"},
	{mapi.PhoneAssistant, mapi.PidTagAssistantTelephoneNumber, "", "assistant"},
	{mapi.PhoneCallback, mapi.PidTagCallbackTelephoneNumber, "", "callback"},
	{mapi.PhoneISDN, mapi.PidTagIsdnNumber, "isdn", ""},
	{mapi.PhoneTelex, mapi.PidTagTelexNumber, "", ""},
	{mapi.PhoneTTYTDD, mapi.PidTagTelecommunicationsDeviceForDeafTelephoneNumber, "", "ttytdd"},
	{mapi.PhoneBusinessFax, mapi.PidTagBusinessFaxNumber, "fax,work", ""},
	{mapi.PhoneHomeFax, mapi.PidTagHomeFaxNumber, "fax,home", ""},
	{mapi.PhonePrimaryFax, mapi.PidTagPrimaryFaxNumber, "fax", ""},
}

var emailKeys = [...][3]mapi.Key{
	{mapi.PidLidEmail1AddressType, mapi.PidLidEmail1EmailAddress, mapi.PidLidEmail1OriginalDisplayName},
	{mapi.PidLidEmail2AddressType, mapi.PidLidEmail2EmailAddress, mapi.PidLidEmail2OriginalDisplayName},
	{mapi.PidLidEmail3AddressType, mapi.PidLidEmail3EmailAddress, mapi.PidLidEmail3OriginalDisplayName},
}

func (vc *vcardWriter) emails(c *mapi.Contact) {
	written := 0
	for _, a := range c.Emails {
		if a.Slot < 1 || a.Slot > len(emailKeys) {
			continue
		}
		k := emailKeys[a.Slot-1]
		if a.SMTPAddress == "" {
			if a.Address != "" {
				vc.used.add(k[0], k[1])
				vc.r.property(k[1], "", item.LossDropped, CodeExchangeAddressNotExported, "a vCard holds SMTP addresses")
			}
			continue
		}
		vc.used.add(k[0], k[1])
		if a.OriginalDisplayName == a.SMTPAddress {
			vc.used.add(k[2])
			vc.r.property(k[2], "", item.LossInternal, CodeDerivedProperty, "follows from the address")
		}
		if written != a.Slot-1 {
			vc.r.property(k[1], "", item.LossApproximated, CodeEmailSlotChanged, "a vCard has no order of addresses")
		}
		vc.typed("EMAIL", cl.EscapeText(cleanLine(a.SMTPAddress)), []string{"internet"}, written == 0)
		written++
	}
}

// attachments writes the photo and reports the other attachments.
func (vc *vcardWriter) attachments(m *mapi.Message, photo *mapi.Attachment) error {
	list, err := m.AttachmentTable()
	if err != nil {
		return err
	}
	list = limited(&vc.r, list, vc.c.limits.MaxAttachments, "PidTagAttachDataBinary", "")
	for i, a := range list {
		code, reason := CodeAttachmentNotCarried, "a vCard carries only the photo"
		if a == photo {
			p, ok := a.Props.Get(mapi.PidTagAttachDataBinary)
			var data []byte
			if ok {
				if data, err = readAll(p.Value(0)); err != nil {
					return err
				}
				if item.Incomplete(p.Value(0)) {
					vc.r.property(mapi.PidTagAttachDataBinary, "attachment["+strconv.Itoa(i)+"]", item.LossApproximated, CodeAttachmentIncomplete, "part of the data is not there")
				}
			}
			switch kind := pictureType(data); {
			case vc.c.noPhoto:
				code, reason = CodeAttachmentNotCarried, "the photo was left out"
			case kind == "":
				code, reason = CodeUnsupportedPhotoType, "a photo is a bmp, gif, jpeg or png"
			default:
				vc.binary("PHOTO", data, kind, "image/"+kind)
				continue
			}
		}
		vc.r.Add(item.Loss{Family: item.FamilyMAPI, Name: "PidTagAttachDataBinary", Kind: item.LossDropped, Code: code,
			Reason: reason, Path: "attachment[" + strconv.Itoa(i) + "]"})
	}
	return nil
}

// list writes a distribution list as a group (RFC 6350 section 6.6.5).
func (vc *vcardWriter) list(f *contact.File, m *mapi.Message, list *mapi.DistributionList) error {
	if err := vc.start(f); err != nil {
		return err
	}
	four := vc.c.vcardVersion == contact.Version40
	vc.used.add(mapi.PidTagMessageClass, mapi.PidTagDisplayName, mapi.PidLidDistributionListName)
	name := list.Name
	if name == "" {
		name, _ = m.String(mapi.PidTagDisplayName)
	}
	if four {
		vc.line("KIND", "group")
	}
	vc.line("FN", cl.EscapeText(cleanLine(name)))
	if !four {
		vc.line("N", structured(name, "", "", "", ""))
	}
	members := []mapi.Key{mapi.PidLidDistributionListMembers, mapi.PidLidDistributionListOneOffMembers,
		mapi.PidLidDistributionListStream, mapi.PidLidDistributionListChecksum}
	vc.used.add(members...)
	if !four {
		vc.r.property(mapi.PidLidDistributionListMembers, "", item.LossDropped, CodeNotInThisVersion, "vCard 3.0 has no groups")
	} else {
		for _, x := range limited(&vc.r, list.Members, vc.c.limits.MaxRecipients, "PidLidDistributionListMembers", "") {
			addr, ok := mailto(item.Address{Addr: x.SMTPAddress})
			if !ok {
				vc.r.property(mapi.PidLidDistributionListMembers, "", item.LossDropped, CodeMemberNotCarried, "a member without an SMTP address")
				continue
			}
			vc.line("MEMBER", addr)
		}
	}
	if err := vc.attachments(m, nil); err != nil {
		return err
	}
	vc.sweep(m)
	return nil
}
