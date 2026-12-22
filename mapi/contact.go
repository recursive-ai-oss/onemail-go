package mapi

import (
	"strings"
	"time"
)

// Gender is PidTagGender.
type Gender uint8

// The genders.
const (
	GenderUnspecified Gender = iota
	GenderFemale
	GenderMale
)

var genderNames = [...]string{"unspecified", "female", "male"}

// String returns "unspecified", "female" or "male".
func (g Gender) String() string { return nameOf(genderNames[:], int(g)) }

// AddressKind names one of a contact's postal addresses.
type AddressKind uint8

// The kinds.
const (
	AddressHome AddressKind = iota + 1
	AddressBusiness
	AddressOther
)

var addressKindNames = [...]string{"none", "home", "business", "other"}

// String returns "home", "business", "other" or "none".
func (k AddressKind) String() string { return nameOf(addressKindNames[:], int(k)) }

// PostalAddress is one postal address of a contact.
type PostalAddress struct {
	Street, City, State, PostalCode, Country, PostOfficeBox string
	// Formatted is the address as one text.
	Formatted string
}

// Empty reports whether every field is empty.
func (a PostalAddress) Empty() bool { return a == PostalAddress{} }

// PhoneKind names a telephone or fax number.
type PhoneKind uint8

// The kinds.
const (
	PhoneBusiness PhoneKind = iota + 1
	PhoneBusiness2
	PhoneHome
	PhoneHome2
	PhoneMobile
	PhoneCar
	PhonePager
	PhoneRadio
	PhonePrimary
	PhoneOther
	PhoneCompany
	PhoneAssistant
	PhoneCallback
	PhoneISDN
	PhoneTelex
	PhoneTTYTDD
	PhoneBusinessFax
	PhoneHomeFax
	PhonePrimaryFax
)

var phones = []struct {
	name string
	id   ID
}{
	{"business", PidTagBusinessTelephoneNumber}, {"business2", PidTagBusiness2TelephoneNumber},
	{"home", PidTagHomeTelephoneNumber}, {"home2", PidTagHome2TelephoneNumber},
	{"mobile", PidTagMobileTelephoneNumber}, {"car", PidTagCarTelephoneNumber},
	{"pager", PidTagPagerTelephoneNumber}, {"radio", PidTagRadioTelephoneNumber},
	{"primary", PidTagPrimaryTelephoneNumber}, {"other", PidTagOtherTelephoneNumber},
	{"company", PidTagCompanyMainTelephoneNumber}, {"assistant", PidTagAssistantTelephoneNumber},
	{"callback", PidTagCallbackTelephoneNumber}, {"isdn", PidTagIsdnNumber},
	{"telex", PidTagTelexNumber}, {"tty-tdd", PidTagTelecommunicationsDeviceForDeafTelephoneNumber},
	{"business-fax", PidTagBusinessFaxNumber}, {"home-fax", PidTagHomeFaxNumber},
	{"primary-fax", PidTagPrimaryFaxNumber},
}

// String returns a lower-case name such as "business-fax".
func (k PhoneKind) String() string {
	if k < 1 || int(k) > len(phones) {
		return "unknown"
	}
	return phones[k-1].name
}

// Phone is one telephone or fax number.
type Phone struct {
	Kind   PhoneKind
	Number string
}

// ElectronicAddress is one of a contact's three email or three fax addresses.
type ElectronicAddress struct {
	// Slot is 1, 2 or 3.
	Slot                              int
	DisplayName, AddressType, Address string
	OriginalDisplayName               string
	// SMTPAddress is the address when it is an SMTP one.
	SMTPAddress string
}

// Contact is what a contact item says (MS-OXOCNTC). It is read when
// [Message.Contact] is called; an absent string is empty.
type Contact struct {
	DisplayName, FileUnder                                    string
	GivenName, MiddleName, Surname, Initials                  string
	NamePrefix, NameSuffix, Nickname                          string
	Gender                                                    Gender
	Company, Department, JobTitle, Profession, OfficeLocation string
	Manager, Assistant, Spouse                                string
	Children                                                  []string
	Hobbies, Notes                                            string
	Categories                                                []string
	// Birthday and Anniversary are the stored instants. BirthDate and
	// AnniversaryDate are the calendar days, at midnight UTC: from the local
	// properties Outlook writes, else from the instants.
	Birthday, BirthDate, Anniversary, AnniversaryDate time.Time
	PersonalHomePage, BusinessHomePage                string
	InstantMessagingAddress, FreeBusyURL              string
	UserFields                                        [4]string
	Home, Business, Other                             PostalAddress
	// Mailing is the copy of the address mail is sent to, and MailingKind
	// which of the three it is, or 0.
	Mailing       PostalAddress
	MailingKind   AddressKind
	Phones        []Phone
	Emails, Faxes []ElectronicAddress
	HasPicture    bool
	Photo         *Attachment
	Certificates  [][]byte
}

// Contact returns the view of a contact (IPM.Contact), and false for any other
// item.
func (m *Message) Contact() (*Contact, bool) {
	if !m.classOneOf("IPM.Contact") {
		return nil, false
	}
	c := &Contact{}
	for _, f := range []struct {
		to *string
		k  Key
	}{
		{&c.DisplayName, PidTagDisplayName}, {&c.FileUnder, PidLidFileUnder},
		{&c.GivenName, PidTagGivenName}, {&c.MiddleName, PidTagMiddleName}, {&c.Surname, PidTagSurname},
		{&c.Initials, PidTagInitials}, {&c.NamePrefix, PidTagDisplayNamePrefix}, {&c.NameSuffix, PidTagGeneration},
		{&c.Nickname, PidTagNickname}, {&c.Company, PidTagCompanyName}, {&c.Department, PidTagDepartmentName},
		{&c.JobTitle, PidTagTitle}, {&c.Profession, PidTagProfession}, {&c.OfficeLocation, PidTagOfficeLocation},
		{&c.Manager, PidTagManagerName}, {&c.Assistant, PidTagAssistant}, {&c.Spouse, PidTagSpouseName},
		{&c.Hobbies, PidTagHobbies}, {&c.Notes, PidTagBody},
		{&c.PersonalHomePage, PidTagPersonalHomePage}, {&c.BusinessHomePage, PidTagBusinessHomePage},
		{&c.InstantMessagingAddress, PidLidInstantMessagingAddress}, {&c.FreeBusyURL, PidLidFreeBusyLocation},
		{&c.UserFields[0], PidLidContactUserField1}, {&c.UserFields[1], PidLidContactUserField2},
		{&c.UserFields[2], PidLidContactUserField3}, {&c.UserFields[3], PidLidContactUserField4},
		{&c.Home.Street, PidTagHomeAddressStreet}, {&c.Home.City, PidTagHomeAddressCity},
		{&c.Home.State, PidTagHomeAddressStateOrProvince}, {&c.Home.PostalCode, PidTagHomeAddressPostalCode},
		{&c.Home.Country, PidTagHomeAddressCountry}, {&c.Home.PostOfficeBox, PidTagHomeAddressPostOfficeBox},
		{&c.Home.Formatted, PidLidHomeAddress},
		{&c.Business.Street, PidLidWorkAddressStreet}, {&c.Business.City, PidLidWorkAddressCity},
		{&c.Business.State, PidLidWorkAddressState}, {&c.Business.PostalCode, PidLidWorkAddressPostalCode},
		{&c.Business.Country, PidLidWorkAddressCountry}, {&c.Business.PostOfficeBox, PidLidWorkAddressPostOfficeBox},
		{&c.Business.Formatted, PidLidWorkAddress},
		{&c.Other.Street, PidTagOtherAddressStreet}, {&c.Other.City, PidTagOtherAddressCity},
		{&c.Other.State, PidTagOtherAddressStateOrProvince}, {&c.Other.PostalCode, PidTagOtherAddressPostalCode},
		{&c.Other.Country, PidTagOtherAddressCountry}, {&c.Other.PostOfficeBox, PidTagOtherAddressPostOfficeBox},
		{&c.Other.Formatted, PidLidOtherAddress},
		{&c.Mailing.Street, PidTagStreetAddress}, {&c.Mailing.City, PidTagLocality},
		{&c.Mailing.State, PidTagStateOrProvince}, {&c.Mailing.PostalCode, PidTagPostalCode},
		{&c.Mailing.Country, PidTagCountry}, {&c.Mailing.PostOfficeBox, PidTagPostOfficeBox},
		{&c.Mailing.Formatted, PidTagPostalAddress},
	} {
		*f.to = m.text(f.k)
	}
	switch v, _ := m.Int32(PidTagGender); v {
	case 1:
		c.Gender = GenderFemale
	case 2:
		c.Gender = GenderMale
	}
	if v, _ := m.Int32(PidLidPostalAddressId); v >= 1 && v <= 3 {
		c.MailingKind = AddressKind(v)
	}
	c.Children, _ = m.Strings(PidTagChildrensNames)
	c.Categories, _ = m.Strings(PidNameKeywords)
	c.Birthday, c.Anniversary = m.utc(PidTagBirthday), m.utc(PidTagWeddingAnniversary)
	date := func(local Key, instant time.Time) time.Time {
		t, ok := m.Time(local)
		if !ok {
			t = instant
		}
		if t.IsZero() {
			return t
		}
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	c.BirthDate = date(PidLidBirthdayLocal, c.Birthday)
	c.AnniversaryDate = date(PidLidWeddingAnniversaryLocal, c.Anniversary)
	for i, p := range phones {
		if values, ok := m.Strings(p.id); ok && len(values) > 0 && values[0] != "" {
			c.Phones = append(c.Phones, Phone{Kind: PhoneKind(i + 1), Number: values[0]})
		}
	}
	c.Emails = m.electronic(emailSlots)
	c.Faxes = m.electronic(faxSlots)
	c.HasPicture = m.flag(PidLidHasPicture)
	attachments, _ := m.AttachmentTable()
	for _, a := range attachments {
		if a.flag(PidTagAttachmentContactPhoto) {
			c.Photo = a
			break
		}
	}
	if p, ok := m.Props.Find(PidTagUserX509Certificate, TypeMulti|TypeBinary); ok {
		for i := range p.Count() {
			if b, err := p.BytesAt(i); err == nil {
				c.Certificates = append(c.Certificates, b)
			}
		}
	}
	return c, true
}

// electronicIDs are the properties of one email or fax slot; a zero name has no
// property.
type electronicIDs struct{ display, addressType, address, original PropertyName }

var emailSlots = []electronicIDs{
	{PidLidEmail1DisplayName, PidLidEmail1AddressType, PidLidEmail1EmailAddress, PidLidEmail1OriginalDisplayName},
	{PidLidEmail2DisplayName, PidLidEmail2AddressType, PidLidEmail2EmailAddress, PidLidEmail2OriginalDisplayName},
	{PidLidEmail3DisplayName, PidLidEmail3AddressType, PidLidEmail3EmailAddress, PidLidEmail3OriginalDisplayName},
}

var faxSlots = []electronicIDs{
	{PropertyName{}, PidLidFax1AddressType, PidLidFax1EmailAddress, PidLidFax1OriginalDisplayName},
	{PropertyName{}, PidLidFax2AddressType, PidLidFax2EmailAddress, PidLidFax2OriginalDisplayName},
	{PropertyName{}, PidLidFax3AddressType, PidLidFax3EmailAddress, PidLidFax3OriginalDisplayName},
}

func (m *Message) electronic(slots []electronicIDs) []ElectronicAddress {
	var out []ElectronicAddress
	text := func(n PropertyName) string {
		if n == (PropertyName{}) {
			return ""
		}
		return m.text(n)
	}
	for i, s := range slots {
		a := ElectronicAddress{Slot: i + 1, DisplayName: text(s.display), AddressType: text(s.addressType),
			Address: text(s.address), OriginalDisplayName: text(s.original)}
		if a.DisplayName == "" && a.AddressType == "" && a.Address == "" {
			continue
		}
		if asciiEqualFold(a.AddressType, "SMTP") || a.AddressType == "" && strings.Contains(a.Address, "@") {
			a.SMTPAddress = a.Address
		}
		out = append(out, a)
	}
	return out
}
