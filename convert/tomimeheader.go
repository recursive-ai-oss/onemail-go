package convert

import (
	"encoding/base64"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// definition is a header field the properties of an item give.
type definition struct {
	name string
	// write adds the field; nil when the properties give none.
	write func(*eml.Header) error
	// agrees reports whether a received field says the same, and whether it
	// spells an address differently.
	agrees func(eml.Field) (same, spelled bool)
	// implied marks a field that is only added to a header block received
	// with the item, never to one built from properties.
	implied bool
	done    bool
}

type headerBuilder struct {
	ex     *exporter
	path   string
	fields []*definition
	byName map[string]*definition
}

func (b *headerBuilder) define(name string, write func(*eml.Header) error, agrees func(eml.Field) (bool, bool)) *definition {
	d := &definition{name: name, write: write, agrees: agrees}
	b.fields = append(b.fields, d)
	b.byName[strings.ToLower(name)] = d
	return d
}

// text defines a free text field.
func (b *headerBuilder) text(name, value string) {
	value = cleanLine(value)
	b.define(name, func(h *eml.Header) error { return h.Add(name, value) }, func(f eml.Field) (bool, bool) {
		return strings.Join(strings.Fields(f.Text()), " ") == strings.Join(strings.Fields(value), " "), false
	})
}

func (b *headerBuilder) ids(name, value string, k mapi.ID, used keySet) {
	if !strings.Contains(value, "<") {
		value = "<" + value + ">"
	}
	parsed, _ := eml.ParseMessageIDs([]byte(value))
	var list []string
	for _, id := range parsed {
		if headerToken(id) != "" {
			list = append(list, id)
		}
	}
	if len(list) == 0 {
		return
	}
	used.add(k)
	b.define(name, func(h *eml.Header) error {
		// One identifier to a line keeps long lists within the line limit.
		return h.Add(name, brackets(list))
	}, func(f eml.Field) (bool, bool) { return slices.Equal(f.IDs(), list), false })
}

func (b *headerBuilder) addresses(name string, list []item.Address) {
	if len(list) == 0 {
		return
	}
	out := make([]eml.Address, len(list))
	for i, a := range list {
		out[i] = eml.Address{Name: cleanLine(a.Name), Addr: a.Addr}
		if out[i].Name == a.Addr {
			out[i].Name = ""
		}
	}
	b.define(name, func(h *eml.Header) error { return h.SetAddresses(name, out...) }, func(f eml.Field) (bool, bool) {
		var got []eml.Address
		for _, a := range f.Addresses() {
			if a.Group {
				for _, m := range a.Members {
					got = append(got, eml.Address{Name: m.Name, Addr: m.Addr})
				}
			} else {
				got = append(got, eml.Address{Name: a.Name, Addr: a.Addr})
			}
		}
		if len(got) != len(out) {
			return false, false
		}
		count := map[string]int{}
		spelled := map[[2]string]int{}
		for _, a := range out {
			count[strings.ToLower(a.Addr)]++
			spelled[[2]string{a.Name, a.Addr}]++
		}
		differs := false
		for _, a := range got {
			k := strings.ToLower(a.Addr)
			if count[k] == 0 {
				return false, false
			}
			count[k]--
			if a.Name == a.Addr {
				a.Name = ""
			}
			if s := [2]string{a.Name, a.Addr}; spelled[s] > 0 {
				spelled[s]--
			} else {
				differs = true
			}
		}
		return true, differs
	})
}

// sendable reports whether an address can be written in a header field.
func sendable(addr string) bool {
	if addr == "" || len(addr) > 900 || strings.IndexByte(addr, '@') < 0 {
		return false
	}
	if strings.HasPrefix(addr, `"`) {
		return !strings.ContainsAny(addr, "\r\n\x00<>")
	}
	return strings.IndexFunc(addr, func(r rune) bool { return r <= ' ' || r == 0x7F || strings.ContainsRune("<>(),;:\"", r) }) < 0
}

// address checks a resolved address of the properties named, reporting what
// becomes of an Exchange or unusable one.
func (b *headerBuilder) address(a item.Address, path string, used keySet, addressType, email mapi.ID) bool {
	// An Exchange address that was not resolved is its distinguished name,
	// from which nothing is guessed, whatever it looks like.
	if a.X500 != "" && a.Addr == a.X500 || !sendable(a.Addr) {
		b.ex.r.property(email, path, item.LossDropped, "address-unresolved", "no SMTP address is known")
		return false
	}
	if a.X500 != "" {
		for _, k := range []mapi.ID{addressType, email} {
			b.ex.r.property(k, path, item.LossApproximated, "exchange-address-written-as-smtp", "the SMTP address is written")
		}
	}
	used.add(addressType, email)
	return true
}

// header builds the header fields of a message, without those of its MIME
// structure. It also returns, for each row of the recipient table, the
// properties that the fields carry.
func (ex *exporter) header(m *mapi.Message, path string, used keySet) (*eml.Header, []keySet, error) {
	b := &headerBuilder{ex: ex, path: path, byName: map[string]*definition{}}

	var from, sender []item.Address
	if list := m.From(); len(list) > 0 {
		ids := representingIDs
		if text1(m, ids.email) == "" && text1(m, ids.smtp) == "" {
			ids = senderIDs
		}
		if b.address(list[0], path, used, ids.addressType, ids.email) {
			used.add(ids.name, ids.smtp)
			from = list[:1]
		}
	}
	b.addresses("From", from)
	a, onBehalf := m.Sender()
	// The author's own distinguished name says it is the author, though no
	// address was found for it here.
	if onBehalf && len(m.From()) > 0 && a.X500 != "" && strings.EqualFold(a.X500, m.From()[0].X500) {
		used.add(senderIDs.name, senderIDs.addressType, senderIDs.email, senderIDs.smtp)
	} else if onBehalf {
		if b.address(a, path, used, senderIDs.addressType, senderIDs.email) {
			used.add(senderIDs.name, senderIDs.smtp)
			sender = []item.Address{a}
		}
		b.addresses("Sender", sender)
	} else if len(from) > 0 {
		// The sender is the author: no field, and a received one must say so.
		if text1(m, senderIDs.email) != "" {
			used.add(senderIDs.name, senderIDs.addressType, senderIDs.email, senderIDs.smtp)
			if b.addresses("Sender", from); len(b.fields) > 0 {
				b.byName["sender"].implied = true
			}
		}
	}

	rows, err := m.RecipientTable()
	if err != nil {
		return nil, nil, err
	}
	if len(rows) > ex.c.limits.MaxRecipients {
		rows = rows[:ex.c.limits.MaxRecipients]
	}
	carried := make([]keySet, len(rows))
	resolved := map[mapi.RecipientType][]item.Address{mapi.RecipientTo: m.To(), mapi.RecipientCc: m.Cc(), mapi.RecipientBcc: m.Bcc()}
	next := map[mapi.RecipientType]int{}
	lists := map[mapi.RecipientType][]item.Address{}
	for i, r := range rows {
		carried[i] = keys()
		kind := r.Type()
		list, ok := resolved[kind]
		if !ok || next[kind] >= len(list) {
			continue
		}
		a := list[next[kind]]
		next[kind]++
		if kind == mapi.RecipientBcc && !ex.c.bcc {
			ex.r.property(mapi.PidTagRecipientType, at(path, "recipient"), item.LossDropped, "bcc-not-written", "blind recipients are not named")
			continue
		}
		if b.address(a, at(path, "recipient"), carried[i], mapi.PidTagAddressType, mapi.PidTagEmailAddress) {
			carried[i].add(mapi.PidTagRecipientType, mapi.PidTagDisplayName, mapi.PidTagRecipientDisplayName, mapi.PidTagSmtpAddress)
			lists[kind] = append(lists[kind], a)
		}
	}
	b.addresses("To", lists[mapi.RecipientTo])
	b.addresses("Cc", lists[mapi.RecipientCc])
	if ex.c.bcc {
		b.addresses("Bcc", lists[mapi.RecipientBcc])
	}

	if data, ok := m.Binary(mapi.PidTagReplyRecipientEntries); ok {
		list := m.ReplyTo()
		entries, _ := mapi.ParseEntryList(data)
		if len(entries) > len(list) {
			ex.r.property(mapi.PidTagReplyRecipientEntries, path, item.LossDropped, "reply-to-unresolved", "an address book entry")
		}
		var out []item.Address
		for _, a := range list {
			if len(out) >= ex.c.limits.MaxRecipients {
				break
			}
			if sendable(a.Addr) {
				out = append(out, a)
			} else {
				ex.r.property(mapi.PidTagReplyRecipientEntries, path, item.LossDropped, "reply-to-unresolved", "no SMTP address is known")
			}
		}
		if len(out) > 0 {
			used.add(mapi.PidTagReplyRecipientEntries)
			b.addresses("Reply-To", out)
		}
	}

	if s, ok := m.Subject(); ok {
		used.add(mapi.PidTagSubject)
		if raw, _ := m.String(mapi.PidTagSubject); raw != s {
			ex.r.property(mapi.PidTagSubject, path, item.LossInternal, "subject-prefix-marker-removed", "the marker is not text")
		}
		b.text("Subject", s)
	} else {
		prefix, hasPrefix := m.String(mapi.PidTagSubjectPrefix)
		rest, hasRest := m.String(mapi.PidTagNormalizedSubject)
		if hasPrefix || hasRest {
			used.add(mapi.PidTagSubjectPrefix, mapi.PidTagNormalizedSubject)
			b.text("Subject", prefix+rest)
		}
	}

	submitted, delivered := time1(m, mapi.PidTagClientSubmitTime), time1(m, mapi.PidTagMessageDeliveryTime)
	date, source := submitted, mapi.PidTagClientSubmitTime
	if date.IsZero() {
		date, source = delivered, mapi.PidTagMessageDeliveryTime
	}
	if !date.IsZero() && date.Year() >= 1900 && date.Year() <= 9999 {
		used.add(source)
		written := date.UTC().Truncate(time.Second)
		if !written.Equal(date) {
			ex.r.property(source, path, item.LossApproximated, "date-sub-second-dropped", "mail dates hold whole seconds")
		}
		b.define("Date", func(h *eml.Header) error { return h.SetDate("Date", written) }, func(f eml.Field) (bool, bool) {
			d, ok := f.Date()
			return ok && d.Time.Sub(date).Abs() <= time.Second, false
		})
		if source == mapi.PidTagMessageDeliveryTime {
			ex.r.property(source, path, item.LossApproximated, "date-from-delivery-time", "the item has no submit time")
		}
	}

	if s, ok := m.String(mapi.PidTagInternetMessageId); ok {
		b.ids("Message-ID", s, mapi.PidTagInternetMessageId, used)
	}
	if s, ok := m.String(mapi.PidTagInReplyToId); ok {
		b.ids("In-Reply-To", s, mapi.PidTagInReplyToId, used)
	}
	if s, ok := m.String(mapi.PidTagInternetReferences); ok {
		b.ids("References", s, mapi.PidTagInternetReferences, used)
	}

	// choice defines a field whose value is one of a list.
	choice := func(name string, id mapi.ID, values []string) {
		v, ok := m.Int32(id)
		switch {
		case !ok:
		case v < 0 || int(v) >= len(values):
			ex.r.property(id, path, item.LossDropped, "value-out-of-range", "no header value stands for it")
			used.add(id)
		case values[v] == "":
			ex.r.property(id, path, item.LossInternal, "default-value-not-written", "the absence of the field says it")
			used.add(id)
		default:
			used.add(id)
			b.text(name, values[v])
		}
	}
	choice("Importance", mapi.PidTagImportance, importances[:])
	choice("Sensitivity", mapi.PidTagSensitivity, sensitivities[:])
	if words, ok := m.Strings(mapi.PidNameKeywords); ok && len(words) > 0 {
		used.add(mapi.PidNameKeywords)
		if slices.ContainsFunc(words, func(w string) bool { return strings.Contains(w, ",") }) {
			ex.r.property(mapi.PidNameKeywords, path, item.LossApproximated, "keyword-split", "a comma separates keywords")
		}
		b.text("Keywords", strings.Join(words, ", "))
	}
	if s, ok := m.String(mapi.PidTagConversationTopic); ok {
		used.add(mapi.PidTagConversationTopic)
		b.text("Thread-Topic", s)
	}
	if index, ok := m.Binary(mapi.PidTagConversationIndex); ok && len(index) > 0 && len(index) <= 600 {
		used.add(mapi.PidTagConversationIndex)
		b.text("Thread-Index", base64.StdEncoding.EncodeToString(index))
	}
	for _, request := range []struct {
		name string
		id   mapi.ID
	}{{"Disposition-Notification-To", mapi.PidTagReadReceiptRequested}, {"Return-Receipt-To", mapi.PidTagOriginatorDeliveryReportRequested}} {
		v, ok := m.Bool(request.id)
		switch {
		case !ok:
		case !v:
			ex.r.property(request.id, path, item.LossInternal, "default-value-not-written", "the absence of the field says it")
			used.add(request.id)
		case len(from) > 0:
			used.add(request.id)
			name := request.name
			b.define(name, func(h *eml.Header) error { return h.SetAddresses(name, eml.Address{Addr: from[0].Addr}) },
				func(eml.Field) (bool, bool) { return true, false })
		}
	}
	for p := range m.Props.All() {
		if p.Name == nil || p.Name.Set != mapi.PSInternetHeaders || p.Name.Name == "" {
			continue
		}
		name := p.Name.Name
		// Fields that describe the structure written, or that other
		// properties give, are not taken from here.
		if _, taken := b.byName[strings.ToLower(name)]; taken || notGeneric(name) || isMapped(name) || !fieldName(name) {
			continue
		}
		if s, ok := m.Text(p, 0); ok {
			used.add(*p.Name)
			b.text(name, s)
		}
	}

	h, err := b.assemble(m, used)
	return h, carried, err
}

func isMapped(name string) bool {
	return slices.ContainsFunc(mappedOnce, func(n string) bool { return strings.EqualFold(n, name) })
}

func fieldName(s string) bool {
	return len(s) <= 900 && strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r >= 0x7F || r == ':' }) < 0
}

// add writes one field, as encoded words where the value alone would not be
// ASCII, and leaves out one that cannot be folded into lines of mail.
func (b *headerBuilder) add(h *eml.Header, d *definition) error {
	n := h.Len()
	if err := d.write(h); err != nil || h.Len() == n {
		return nil
	}
	f := h.At(h.Len() - 1)
	if !plain(f.Raw()) {
		if err := h.Replace(h.Len()-1, f); err != nil {
			return err
		}
		h.Remove(h.Len() - 1)
		if err := h.Add(d.name, eml.EncodeWords(f.Text())); err != nil || !plain(h.At(h.Len()-1).Raw()) {
			if err == nil {
				h.Remove(h.Len() - 1)
			}
			b.ex.r.Add(item.Loss{Family: item.FamilyMIME, Name: d.name, Path: b.path, Kind: item.LossDropped,
				Code: "value-out-of-range", Reason: "the value cannot be written in a header field"})
		}
	}
	return nil
}

// plain reports whether a field's value is printable ASCII in lines no longer
// than mail allows.
func plain(raw []byte) bool {
	line := 0
	for _, c := range raw {
		switch {
		case c == '\n':
			line = 0
		case c == '\r' || c == '\t':
		case c < ' ' || c >= 0x7F:
			return false
		default:
			if line++; line > 900 {
				return false
			}
		}
	}
	return true
}

// received returns the fields of PidTagTransportMessageHeaders, leaving out
// lines that are no header field.
func (b *headerBuilder) received(s string) (*eml.Header, error) {
	var block strings.Builder
	kept := false
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			name, _, ok := strings.Cut(line, ":")
			name = strings.TrimRight(name, " \t")
			if kept = ok && name != "" && fieldName(name); !kept {
				b.ex.r.property(mapi.PidTagTransportMessageHeaders, b.path, item.LossDropped, "transport-header-line-skipped", "not a header field")
				continue
			}
		} else if !kept {
			continue
		}
		block.WriteString(strings.Map(func(r rune) rune {
			if r < ' ' && r != '\t' || r == 0x7F {
				return -1
			}
			return r
		}, line))
		block.WriteString("\r\n")
	}
	block.WriteString("\r\n")
	parsed, err := eml.Parse([]byte(block.String()), eml.WithoutEmbeddedMessages())
	if err != nil {
		return nil, err
	}
	return &parsed.Root.Header, nil
}

// assemble puts the fields in order: those received with the item as the base,
// else those of the properties.
func (b *headerBuilder) assemble(m *mapi.Message, used keySet) (*eml.Header, error) {
	h := &eml.Header{}
	stored, ok := m.String(mapi.PidTagTransportMessageHeaders)
	if !ok || b.ex.c.noTransport {
		for _, d := range b.fields {
			if !d.implied {
				if err := b.add(h, d); err != nil {
					return nil, err
				}
			}
		}
		return h, nil
	}
	used.add(mapi.PidTagTransportMessageHeaders)
	b.ex.r.property(mapi.PidTagTransportMessageHeaders, b.path, item.LossApproximated, "transport-headers-rewritten", "the header block is written anew")
	received, err := b.received(stored)
	if err != nil {
		return nil, err
	}
	// keep copies a received field, rewriting one that mail cannot carry.
	keep := func(f eml.Field) error {
		if plain(f.Raw()) {
			return h.Insert(h.Len(), f)
		}
		value := cleanLine(f.Text())
		return b.add(h, &definition{name: f.Name(), write: func(h *eml.Header) error { return h.Add(f.Name(), value) }})
	}
	for _, f := range fields(received) {
		name := f.Name()
		if notGeneric(name) && !strings.EqualFold(name, "Received") && !strings.EqualFold(name, "Return-Path") ||
			strings.EqualFold(name, "Lines") || strings.EqualFold(name, "Bcc") && !b.ex.c.bcc {
			continue
		}
		d := b.byName[strings.ToLower(name)]
		if d == nil {
			if err := keep(f); err != nil {
				return nil, err
			}
			continue
		}
		if d.done {
			// A second field of a name the properties give once.
			if !isMapped(name) {
				if err := keep(f); err != nil {
					return nil, err
				}
			}
			continue
		}
		d.done = true
		switch same, spelled := d.agrees(f); {
		case same:
			if spelled {
				b.ex.r.Add(item.Loss{Family: item.FamilyMIME, Name: d.name, Path: b.path, Kind: item.LossApproximated,
					Code: "address-spelling-from-transport-header", Reason: "the received spelling is kept"})
			}
			err = keep(f)
		default:
			b.ex.r.Add(item.Loss{Family: item.FamilyMIME, Name: d.name, Path: b.path, Kind: item.LossOverridden,
				Code: "transport-header-overridden", Reason: "the property differs"})
			err = b.add(h, d)
		}
		if err != nil {
			return nil, err
		}
	}
	for _, d := range b.fields {
		if !d.done && !d.implied {
			if err := b.add(h, d); err != nil {
				return nil, err
			}
		}
	}
	return h, nil
}
