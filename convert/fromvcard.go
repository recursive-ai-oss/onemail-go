package convert

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/contact"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/internal/ascii"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// FromVCard converts a card to an Outlook contact by the rules of MS-OXVCARD
// section 2.1.3. A group card (KIND:group) gives a contact too, its members
// reported, unless [WithGroupsAsLists] is given. Nothing named by a URI is
// fetched.
//
// The options are [WithGroupsAsLists] and [WithLimits].
func FromVCard(card *contact.Card, opts ...Option) (*mapi.Message, item.LossReport, error) {
	im := &vcardReader{c: newConfig(opts), card: card, used: map[*cl.Property]bool{}}
	var m *mapi.Message
	if im.c.groupsAsLists && strings.EqualFold(card.CardKind(), "group") {
		m = im.list()
	} else {
		m = im.contact()
	}
	im.sweep()
	return m, im.r.Report(), nil
}

type vcardReader struct {
	c    *config
	r    reporter
	card *contact.Card
	used map[*cl.Property]bool
}

func (im *vcardReader) lose(name string, kind item.LossKind, code item.Code, reason string) {
	im.r.Add(item.Loss{Family: item.FamilyVCard, Name: name, Kind: kind, Code: code, Reason: reason})
}

// lines returns the properties of a name and marks them as carried.
func (im *vcardReader) lines(name string) []*cl.Property {
	list := im.card.Component.Properties(name)
	for _, p := range list {
		im.used[p] = true
	}
	return list
}

// first returns the text of the first property of a name, and reports the
// others.
func (im *vcardReader) first(name string) string {
	list := im.card.Component.Properties(name)
	if len(list) == 0 {
		return ""
	}
	im.used[list[0]] = true
	for _, p := range list[1:] {
		im.used[p] = true
		im.lose(name, item.LossDropped, CodeAdditionalValueNotMapped, "a contact has one")
	}
	return crlfText(im.card.Text(list[0]))
}

// sweep reports the properties nothing was made from.
func (im *vcardReader) sweep() {
	for _, it := range im.card.Component.Nodes() {
		p, ok := it.(*cl.Property)
		if !ok || p.Kind() != cl.LineProperty || p.Name() == "" || im.used[p] {
			continue
		}
		name := ascii.UpperASCII(p.Name())
		if group := p.Group(); group != "" {
			name = group + "." + name
		}
		switch ascii.UpperASCII(p.Name()) {
		case "VERSION", "PRODID", "MAILER":
			im.lose(name, item.LossInternal, CodeVCardBookkeeping, "describes the card")
		default:
			im.lose(name, item.LossDropped, CodeNoContactMapping, "has no property of a contact")
		}
	}
}

// types returns the types of a property in lower case, and whether it is marked
// as preferred.
func types(p *cl.Property) (list []string, preferred bool) {
	for _, q := range p.Params() {
		switch {
		case strings.EqualFold(q.Name, "PREF"):
			preferred = true
		case q.Values == nil:
			list = append(list, strings.ToLower(q.Name))
		case strings.EqualFold(q.Name, "TYPE"):
			for _, v := range q.Values {
				for _, t := range strings.Split(v, ",") {
					list = append(list, strings.ToLower(strings.TrimSpace(t)))
				}
			}
		}
	}
	return list, preferred || slices.Contains(list, "pref")
}

var vcardClasses = map[string]int32{"PUBLIC": 0, "PRIVATE": 2, "CONFIDENTIAL": 3}

func (im *vcardReader) contact() *mapi.Message {
	m := mapi.NewMessage()
	o := &m.Object
	set(o, mapi.String(mapi.PidTagMessageClass, "IPM.Contact"))
	add := func(k mapi.Key, s string) { setText(o, k, s) }

	// Names.
	var name contact.Name
	if n := im.card.Component.Properties("N"); len(n) > 0 {
		im.used[n[0]] = true
		for _, p := range n[1:] {
			im.used[p] = true
			im.lose("N", item.LossDropped, CodeAdditionalValueNotMapped, "a contact has one name")
		}
		if names := im.card.Names(); len(names) > 0 {
			name = names[0]
		}
	}
	joined := func(list []string) string { return strings.Join(slices.DeleteFunc(slices.Clone(list), empty), ",") }
	surname, given, middle := joined(name.Family), joined(name.Given), joined(name.Additional)
	prefix, suffix := joined(name.Prefixes), joined(name.Suffixes)
	display := im.first("FN")
	if display == "" {
		display = strings.Join(slices.DeleteFunc([]string{prefix, given, middle, surname, suffix}, empty), " ")
	}
	add(mapi.PidTagSurname, surname)
	add(mapi.PidTagGivenName, given)
	add(mapi.PidTagMiddleName, middle)
	add(mapi.PidTagDisplayNamePrefix, prefix)
	add(mapi.PidTagGeneration, suffix)
	add(mapi.PidTagDisplayName, display)
	add(mapi.PidTagSubject, display)
	add(mapi.PidTagNormalizedSubject, display)
	add(mapi.PidTagConversationTopic, display)
	fileUnder := display
	if surname != "" && given != "" {
		fileUnder = surname + ", " + given
	}
	add(mapi.PidLidFileUnder, fileUnder)

	var nicknames []string
	if len(im.lines("NICKNAME")) > 0 {
		nicknames = im.card.Nicknames()
	}
	add(mapi.PidTagNickname, strings.Join(nicknames, ","))

	if len(im.lines("ORG")) > 0 {
		if list := im.card.Organizations(); len(list) > 0 && len(list[0]) > 0 {
			add(mapi.PidTagCompanyName, list[0][0])
			units := slices.DeleteFunc(slices.Clone(list[0][1:]), empty)
			if len(units) > 1 {
				im.lose("ORG", item.LossApproximated, CodeOrgUnitsMerged, "a contact has one department")
			}
			add(mapi.PidTagDepartmentName, strings.Join(units, ", "))
			if len(list) > 1 {
				im.lose("ORG", item.LossDropped, CodeAdditionalValueNotMapped, "a contact has one company")
			}
		}
	}
	add(mapi.PidTagTitle, im.first("TITLE"))
	add(mapi.PidTagProfession, im.first("ROLE"))
	var notes []string
	for _, p := range im.lines("NOTE") {
		notes = append(notes, crlfText(im.card.Text(p)))
	}
	add(mapi.PidTagBody, strings.Join(notes, "\r\n"))
	if len(im.lines("CATEGORIES")) > 0 {
		if list := im.card.Categories(); len(list) > 0 {
			set(o, mapi.Strings(mapi.PidNameKeywords, list...))
		}
	}

	mailing := im.addresses(o)
	im.phones(o)
	im.emails(o, display)

	im.date(o, "BDAY", mapi.PidTagBirthday, mapi.PidLidBirthdayLocal)
	for _, name := range []string{"ANNIVERSARY", "X-MS-ANNIVERSARY", "X-ANNIVERSARY"} {
		if len(im.card.Component.Properties(name)) > 0 {
			im.date(o, name, mapi.PidTagWeddingAnniversary, mapi.PidLidWeddingAnniversaryLocal)
			break
		}
	}

	for _, p := range im.lines("URL") {
		kinds, _ := types(p)
		k := mapi.PidTagBusinessHomePage
		if slices.Contains(kinds, "home") {
			k = mapi.PidTagPersonalHomePage
		}
		if _, ok := o.Props.Get(k); ok {
			im.lose("URL", item.LossDropped, CodeAdditionalValueNotMapped, "a contact has a home and a business page")
			continue
		}
		add(k, im.card.Text(p))
	}
	add(mapi.PidLidFreeBusyLocation, im.first("FBURL"))
	var children []string
	for _, p := range im.lines("X-MS-CHILD") {
		children = append(children, im.card.Text(p))
	}
	if len(children) > 0 {
		set(o, mapi.Strings(mapi.PidTagChildrensNames, children...))
	}
	for i, p := range im.lines("X-MS-TEXT") {
		fields := []mapi.Key{mapi.PidLidContactUserField1, mapi.PidLidContactUserField2, mapi.PidLidContactUserField3, mapi.PidLidContactUserField4}
		if i >= len(fields) {
			im.lose("X-MS-TEXT", item.LossDropped, CodeAdditionalValueNotMapped, "a contact has four user fields")
			break
		}
		add(fields[i], crlfText(im.card.Text(p)))
	}
	add(mapi.PidLidInstantMessagingAddress, im.first("X-MS-IMADDRESS"))
	spouse := "X-MS-SPOUSE"
	if len(im.card.Component.Properties(spouse)) == 0 {
		spouse = "X-SPOUSE"
	}
	add(mapi.PidTagSpouseName, im.first(spouse))
	add(mapi.PidTagManagerName, im.first("X-MS-MANAGER"))
	add(mapi.PidTagAssistant, im.first("X-MS-ASSISTANT"))
	add(mapi.PidTagHobbies, im.first("X-MS-INTERESTS"))
	if s := im.first("X-MS-OL-DEFAULT-POSTAL-ADDRESS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= 3 && mailing == 0 {
			mailing = mapi.AddressKind(n)
		}
	}
	if mailing != 0 {
		im.mailingCopy(o, mailing)
	}

	if s := im.first("GENDER"); s != "" {
		sex, identity, _ := strings.Cut(s, ";")
		switch ascii.UpperASCII(sex) {
		case "F":
			set(o, mapi.Int16(mapi.PidTagGender, 1))
		case "M":
			set(o, mapi.Int16(mapi.PidTagGender, 2))
		default:
			identity = s
		}
		if identity != "" {
			im.lose("GENDER", item.LossDropped, CodeGenderIdentityDropped, "a contact holds female or male")
		}
	}
	sensitivity := int32(0)
	if s := im.first("CLASS"); s != "" {
		n, ok := vcardClasses[ascii.UpperASCII(s)]
		if !ok {
			im.lose("CLASS", item.LossDropped, CodeClassNotMapped, "no sensitivity has this value")
		}
		sensitivity = n
	}
	set(o, mapi.Int32(mapi.PidTagSensitivity, sensitivity))
	if len(im.lines("REV")) > 0 {
		if t, ok := im.card.RevisionTime(); ok {
			set(o, mapi.Time(mapi.PidTagLastModificationTime, t))
		}
	}
	im.media(m)
	return m
}

func empty(s string) bool { return s == "" }

// date stores BDAY or an anniversary as Outlook does: the day at 11:59 UTC,
// and at midnight as the local date.
func (im *vcardReader) date(o *mapi.Object, name string, utc, local mapi.Key) {
	s := im.first(name)
	if s == "" {
		return
	}
	d, ok := cl.ParsePartialDate(s)
	if !ok || d.Year < 1601 || d.Month < 1 || d.Month > 12 || d.Day < 1 || d.Day > 31 {
		im.lose(name, item.LossDropped, CodePartialDate, "a contact holds a whole date")
		return
	}
	if d.Hour >= 0 {
		im.lose(name, item.LossApproximated, CodeTimeOfDayDropped, "the day is kept")
	}
	day := time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC)
	set(o, mapi.Time(utc, day.Add(11*time.Hour+59*time.Minute)), mapi.Time(local, day))
}

// postal are the properties of one address: the parts of ADR without the
// extended address, then the formatted text.
type postal [7]mapi.Key

var postalKeys = map[mapi.AddressKind]postal{
	mapi.AddressHome: {mapi.PidTagHomeAddressPostOfficeBox, mapi.PidTagHomeAddressStreet, mapi.PidTagHomeAddressCity,
		mapi.PidTagHomeAddressStateOrProvince, mapi.PidTagHomeAddressPostalCode, mapi.PidTagHomeAddressCountry, mapi.PidLidHomeAddress},
	mapi.AddressBusiness: {mapi.PidLidWorkAddressPostOfficeBox, mapi.PidLidWorkAddressStreet, mapi.PidLidWorkAddressCity,
		mapi.PidLidWorkAddressState, mapi.PidLidWorkAddressPostalCode, mapi.PidLidWorkAddressCountry, mapi.PidLidWorkAddress},
	mapi.AddressOther: {mapi.PidTagOtherAddressPostOfficeBox, mapi.PidTagOtherAddressStreet, mapi.PidTagOtherAddressCity,
		mapi.PidTagOtherAddressStateOrProvince, mapi.PidTagOtherAddressPostalCode, mapi.PidTagOtherAddressCountry, mapi.PidLidOtherAddress},
}

// addresses stores ADR and LABEL, and returns which address is for mail.
func (im *vcardReader) addresses(o *mapi.Object) mapi.AddressKind {
	var mailing mapi.AddressKind
	im.lines("ADR")
	filled := map[mapi.AddressKind]bool{}
	// A preferred address takes its place before another of the same kind.
	addresses := slices.Clone(im.card.Addresses())
	slices.SortStableFunc(addresses, func(a, b contact.Address) int { return preference(a.Property) - preference(b.Property) })
	for _, a := range addresses {
		kinds, preferred := types(a.Property)
		var into []mapi.AddressKind
		if slices.Contains(kinds, "work") {
			into = append(into, mapi.AddressBusiness)
		}
		if slices.Contains(kinds, "home") {
			into = append(into, mapi.AddressHome)
		}
		if slices.ContainsFunc(kinds, func(t string) bool { return t == "postal" || t == "dom" || t == "intl" || t == "parcel" }) && len(into) == 0 {
			into = append(into, mapi.AddressOther)
		}
		if len(into) == 0 {
			into = []mapi.AddressKind{mapi.AddressBusiness, mapi.AddressOther}
		}
		join := func(list []string) string {
			return crlfText(strings.Join(slices.DeleteFunc(slices.Clone(list), empty), ", "))
		}
		street := join(a.Street)
		if extended := join(a.Extended); extended != "" {
			im.lose("ADR", item.LossApproximated, CodeAddressExtendedMerged, "the extended address joins the street")
			street = strings.Join(slices.DeleteFunc([]string{extended, street}, empty), ", ")
		}
		parts := []string{join(a.POBox), street, join(a.Locality), join(a.Region), join(a.PostalCode), join(a.Country)}
		stored := false
		for _, kind := range into {
			if filled[kind] {
				continue
			}
			filled[kind], stored = true, true
			keys := postalKeys[kind]
			for i, s := range parts {
				setText(o, keys[i], s)
			}
			setText(o, keys[6], formatted(parts))
			if preferred && mailing == 0 {
				mailing = kind
				set(o, mapi.Int32(mapi.PidLidPostalAddressId, int32(kind)))
			}
		}
		if !stored {
			im.lose("ADR", item.LossDropped, CodeAdditionalValueNotMapped, "a contact has three addresses")
		}
	}
	// LABEL is the address as it is printed.
	labels := slices.Clone(im.lines("LABEL"))
	slices.SortStableFunc(labels, func(a, b *cl.Property) int { return preference(a) - preference(b) })
	labelled := map[mapi.AddressKind]bool{}
	for _, p := range labels {
		kinds, _ := types(p)
		kind := mapi.AddressBusiness
		if slices.Contains(kinds, "home") {
			kind = mapi.AddressHome
		} else if !slices.Contains(kinds, "work") {
			kind = mapi.AddressOther
		}
		if labelled[kind] {
			im.lose("LABEL", item.LossDropped, CodeAdditionalValueNotMapped, "an address has one label")
			continue
		}
		labelled[kind] = true
		setText(o, postalKeys[kind][6], crlfText(im.card.Text(p)))
	}
	return mailing
}

// preference orders values: PREF from 1 (RFC 6350 section 5.3), a bare
// TYPE=pref as 1, and those not preferred last.
func preference(p *cl.Property) int {
	if v, ok := p.Param("PREF"); ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 100 {
			return n
		}
	}
	if _, preferred := types(p); preferred {
		return 1
	}
	return 101
}

// formatted writes an address on lines, as PidTagPostalAddress holds it.
func formatted(parts []string) string {
	place := strings.Join(slices.DeleteFunc([]string{parts[2], parts[3], parts[4]}, empty), " ")
	return strings.Join(slices.DeleteFunc([]string{parts[0], parts[1], place, parts[5]}, empty), "\r\n")
}

// mailingCopy repeats the address for mail in the properties of the mailing
// address.
func (im *vcardReader) mailingCopy(o *mapi.Object, kind mapi.AddressKind) {
	set(o, mapi.Int32(mapi.PidLidPostalAddressId, int32(kind)))
	keys := postalKeys[kind]
	for i, k := range mailingKeys {
		if s, ok := o.String(keys[i]); ok {
			set(o, mapi.String(k, s))
		}
	}
	if s, ok := o.String(keys[6]); ok {
		set(o, mapi.String(mapi.PidTagPostalAddress, s))
	}
}

// phones stores TEL: every rule that matches fills its property (MS-OXVCARD
// section 2.1.3.4.1).
func (im *vcardReader) phones(o *mapi.Object) {
	store := func(number string, kinds ...mapi.PhoneKind) bool {
		for _, kind := range kinds {
			id := phoneForms[kind-1].id
			if _, ok := o.Props.Get(id); !ok {
				set(o, mapi.String(id, number))
				return true
			}
		}
		return false
	}
	one := func(name string, p *cl.Property, stored bool) {
		if !stored {
			im.lose(name, item.LossDropped, CodeAdditionalValueNotMapped, "the property for this kind of number is taken")
		}
	}
	for _, p := range im.lines("TEL") {
		number := im.card.Text(p)
		if len(number) > 4 && strings.EqualFold(number[:4], "tel:") {
			number = number[4:]
		}
		kinds, preferred := types(p)
		has := func(t string) bool { return slices.Contains(kinds, t) }
		var targets [][]mapi.PhoneKind
		switch {
		case has("fax"):
			if has("work") {
				targets = append(targets, []mapi.PhoneKind{mapi.PhoneBusinessFax})
			}
			if has("home") {
				targets = append(targets, []mapi.PhoneKind{mapi.PhoneHomeFax})
			}
			if len(targets) == 0 {
				targets = append(targets, []mapi.PhoneKind{mapi.PhonePrimaryFax})
			}
		default:
			if has("work") {
				targets = append(targets, []mapi.PhoneKind{mapi.PhoneBusiness, mapi.PhoneBusiness2})
			}
			if has("home") {
				targets = append(targets, []mapi.PhoneKind{mapi.PhoneHome, mapi.PhoneHome2})
			}
			for _, t := range []struct {
				name string
				kind mapi.PhoneKind
			}{{"cell", mapi.PhoneMobile}, {"car", mapi.PhoneCar}, {"pager", mapi.PhonePager}, {"isdn", mapi.PhoneISDN}, {"msg", mapi.PhoneOther}} {
				if has(t.name) {
					targets = append(targets, []mapi.PhoneKind{t.kind})
				}
			}
			if len(targets) == 0 && !preferred {
				targets = append(targets, []mapi.PhoneKind{mapi.PhoneOther})
			}
		}
		if preferred {
			targets = append(targets, []mapi.PhoneKind{mapi.PhonePrimary})
		}
		stored := false
		for _, t := range targets {
			if store(number, t...) {
				stored = true
			}
		}
		one("TEL", p, stored)
	}
	for _, p := range im.lines("X-MS-TEL") {
		kinds, _ := types(p)
		stored := false
		for _, form := range phoneForms {
			if form.extension != "" && slices.Contains(kinds, form.extension) {
				stored = store(im.card.Text(p), form.kind)
				break
			}
		}
		one("X-MS-TEL", p, stored)
	}
}

// emails stores the first three addresses, and EMAIL;TYPE=tlx as the telex
// number.
func (im *vcardReader) emails(o *mapi.Object, display string) {
	ids := []struct{ display, addressType, address, original mapi.Key }{
		{mapi.PidLidEmail1DisplayName, mapi.PidLidEmail1AddressType, mapi.PidLidEmail1EmailAddress, mapi.PidLidEmail1OriginalDisplayName},
		{mapi.PidLidEmail2DisplayName, mapi.PidLidEmail2AddressType, mapi.PidLidEmail2EmailAddress, mapi.PidLidEmail2OriginalDisplayName},
		{mapi.PidLidEmail3DisplayName, mapi.PidLidEmail3AddressType, mapi.PidLidEmail3EmailAddress, mapi.PidLidEmail3OriginalDisplayName},
	}
	n := 0
	for _, p := range im.lines("EMAIL") {
		address := strings.TrimSpace(im.card.Text(p))
		if len(address) > 7 && strings.EqualFold(address[:7], "mailto:") {
			address = address[7:]
		}
		if kinds, _ := types(p); slices.Contains(kinds, "tlx") {
			if _, ok := o.Props.Get(mapi.PidTagTelexNumber); !ok {
				set(o, mapi.String(mapi.PidTagTelexNumber, address))
				continue
			}
		}
		if address == "" {
			continue
		}
		if n >= len(ids) {
			im.lose("EMAIL", item.LossDropped, CodeAdditionalValueNotMapped, "a contact has three addresses")
			continue
		}
		name := address
		if display != "" {
			name = display + " (" + address + ")"
		}
		set(o, mapi.String(ids[n].display, name), mapi.String(ids[n].addressType, "SMTP"),
			mapi.String(ids[n].address, address), mapi.String(ids[n].original, address))
		n++
	}
}

// certificate reports whether data is one DER sequence, as an X.509
// certificate is.
func certificate(data []byte) bool {
	if len(data) < 4 || data[0] != 0x30 || data[1] != 0x82 {
		return false
	}
	return int(data[2])<<8|int(data[3]) == len(data)-4
}

// media stores the photo and the certificates.
func (im *vcardReader) media(m *mapi.Message) {
	o := &m.Object
	im.lines("PHOTO")
	photo := false
	for _, p := range im.card.Photos() {
		switch kind := pictureType(p.Data); {
		case !p.Inline:
			im.lose("PHOTO", item.LossDropped, CodePhotoNotInline, "nothing is fetched")
		case kind == "":
			im.lose("PHOTO", item.LossDropped, CodeUnsupportedPhotoType, "a photo is a bmp, gif, jpeg or png")
		case photo:
			im.lose("PHOTO", item.LossDropped, CodeAdditionalValueNotMapped, "a contact has one photo")
		default:
			photo = true
			extension := "." + strings.Replace(kind, "jpeg", "jpg", 1)
			m.AddAttachment(mapi.NewAttachment(
				mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachByValue)),
				mapi.String(mapi.PidTagAttachLongFilename, "ContactPicture"+extension),
				mapi.String(mapi.PidTagAttachExtension, extension),
				mapi.String(mapi.PidTagAttachMimeTag, "image/"+kind),
				mapi.Binary(mapi.PidTagAttachDataBinary, p.Data),
				mapi.Bool(mapi.PidTagAttachmentContactPhoto, true)))
			set(o, mapi.Bool(mapi.PidLidHasPicture, true))
		}
	}
	im.lines("KEY")
	var certificates [][]byte
	for _, k := range im.card.Keys() {
		if !k.Inline || !certificate(k.Data) {
			im.lose("KEY", item.LossDropped, CodeKeyNotX509, "a contact holds X.509 certificates")
			continue
		}
		certificates = append(certificates, k.Data)
	}
	if len(certificates) > 0 {
		set(o, mapi.NewMultiProperty(mapi.PidTagUserX509Certificate, mapi.TypeMulti|mapi.TypeBinary, certificates...))
	}
}

// list makes a distribution list of a group card.
func (im *vcardReader) list() *mapi.Message {
	name := im.first("FN")
	var members []mapi.ListMember
	for _, p := range im.lines("MEMBER") {
		uri := strings.TrimSpace(p.Value())
		if len(uri) <= 7 || !strings.EqualFold(uri[:7], "mailto:") {
			im.lose("MEMBER", item.LossDropped, CodeMemberNotCarried, "a member without a mail address")
			continue
		}
		if len(members) >= im.c.limits.MaxRecipients {
			im.lose("MEMBER", item.LossDropped, CodeLimitExceeded, "more members than the limit allows")
			break
		}
		members = append(members, mapi.ListMember{Name: uri[7:], AddressType: "SMTP", Address: uri[7:]})
	}
	im.lines("KIND")
	return mapi.NewDistributionList(name, members)
}
