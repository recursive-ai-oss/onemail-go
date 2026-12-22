package imap

import (
	"math"
	"time"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
)

// Capabilities returns the list of an untagged CAPABILITY response or of a
// [CAPABILITY ...] code, as sent. Capability names do not depend on case.
func (r *Response) Capabilities() ([]string, bool) {
	var values []Value
	switch {
	case r.Kind == Untagged && r.Name == "CAPABILITY":
		values = r.Data
	case r.Code.is("CAPABILITY"):
		values = r.Code.Args
	default:
		return nil, false
	}
	return atoms(values), true
}

func atoms(values []Value) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if s, ok := v.astring(); ok {
			out = append(out, s)
		}
	}
	return out
}

func (r *Response) data(name string) bool { return r.Kind == Untagged && r.Name == name }

// decodeName turns a mailbox name from the wire into text.
func (r *Response) decodeName(raw string) string {
	if r.utf8 {
		return raw
	}
	name, _ := charset.DecodeModifiedUTF7([]byte(raw))
	return name
}

// ListData is a LIST or LSUB response.
type ListData struct {
	// Name is the mailbox name, decoded; RawName is as sent.
	Name, RawName string
	// Delimiter separates the levels of the hierarchy; "" when there is none.
	Delimiter string
	// Attributes are the name attributes, such as \HasChildren.
	Attributes []string
	// Extended holds what follows the name (RFC 5258).
	Extended []Value
}

// List reads a LIST or LSUB response.
func (r *Response) List() (ListData, bool) {
	if !(r.data("LIST") || r.data("LSUB")) || r.HasNumber || len(r.Data) < 3 || r.Data[0].Kind != KindList {
		return ListData{}, false
	}
	raw, ok := r.Data[2].astring()
	if !ok {
		return ListData{}, false
	}
	return ListData{
		Name:       r.decodeName(raw),
		RawName:    raw,
		Delimiter:  r.Data[1].Text(),
		Attributes: atoms(r.Data[0].List),
		Extended:   r.Data[3:],
	}, true
}

// StatusItem is one attribute of a STATUS response.
type StatusItem struct {
	// Name is the attribute in upper case, such as MESSAGES.
	Name  string
	Value Value
}

// MailboxStatus reads a STATUS response: the mailbox name, decoded, and its
// attributes in the order sent.
func (r *Response) MailboxStatus() (mailbox string, items []StatusItem, ok bool) {
	if !r.data("STATUS") || len(r.Data) < 2 || r.Data[1].Kind != KindList {
		return "", nil, false
	}
	raw, ok := r.Data[0].astring()
	if !ok {
		return "", nil, false
	}
	list := r.Data[1].List
	for i := 0; i+1 < len(list); i += 2 {
		items = append(items, StatusItem{upper(list[i].Text()), list[i+1]})
	}
	return r.decodeName(raw), items, true
}

func number32(v Value) (uint32, bool) {
	n, ok := v.Number()
	return uint32(n), ok && n <= math.MaxUint32
}

// Search reads a SEARCH or SORT response: the numbers, and the highest
// mod-sequence when the server adds one (RFC 7162), else 0.
func (r *Response) Search() (numbers []uint32, modSeq uint64, ok bool) {
	if !(r.data("SEARCH") || r.data("SORT")) {
		return nil, 0, false
	}
	numbers = make([]uint32, 0, len(r.Data))
	for i, v := range r.Data {
		if v.Kind == KindList && i == len(r.Data)-1 && len(v.List) == 2 && equalFold(v.List[0].Text(), "MODSEQ") {
			modSeq, _ = v.List[1].Number()
			break
		}
		n, ok := number32(v)
		if !ok {
			return nil, 0, false
		}
		numbers = append(numbers, n)
	}
	return numbers, modSeq, true
}

// ESearchData is an ESEARCH response (RFC 4731).
type ESearchData struct {
	// Tag is the tag of the command it answers, or "".
	Tag string
	// UID says that the numbers are UIDs.
	UID bool
	// Items are the results, such as MIN and ALL, by upper-case name.
	Items []StatusItem
}

// ESearch reads an ESEARCH response.
func (r *Response) ESearch() (ESearchData, bool) {
	var d ESearchData
	if !r.data("ESEARCH") {
		return d, false
	}
	v := r.Data
	if len(v) > 0 && v[0].Kind == KindList {
		if l := v[0].List; len(l) == 2 && equalFold(l[0].Text(), "TAG") {
			d.Tag = l[1].Text()
		}
		v = v[1:]
	}
	if len(v) > 0 && equalFold(v[0].Text(), "UID") {
		d.UID, v = true, v[1:]
	}
	for i := 0; i+1 < len(v); i += 2 {
		d.Items = append(d.Items, StatusItem{upper(v[i].Text()), v[i+1]})
	}
	return d, true
}

// Namespace is one namespace of a NAMESPACE response (RFC 2342).
type Namespace struct {
	Prefix, Delimiter string
}

// Namespaces reads a NAMESPACE response.
func (r *Response) Namespaces() (personal, otherUsers, shared []Namespace, ok bool) {
	if !r.data("NAMESPACE") || len(r.Data) < 3 {
		return nil, nil, nil, false
	}
	read := func(v Value) (out []Namespace) {
		for _, n := range v.List {
			if len(n.List) < 2 {
				continue
			}
			raw, _ := n.List[0].astring()
			out = append(out, Namespace{r.decodeName(raw), n.List[1].Text()})
		}
		return out
	}
	return read(r.Data[0]), read(r.Data[1]), read(r.Data[2]), true
}

// Vanished reads a VANISHED response (RFC 7162): the UIDs that are gone, and
// whether they went before the mailbox was selected.
func (r *Response) Vanished() (uids SeqSet, earlier, ok bool) {
	if !r.data("VANISHED") {
		return SeqSet{}, false, false
	}
	v := r.Data
	if len(v) > 0 && v[0].Kind == KindList {
		earlier = len(v[0].List) == 1 && equalFold(v[0].List[0].Text(), "EARLIER")
		v = v[1:]
	}
	if len(v) != 1 {
		return SeqSet{}, false, false
	}
	uids, err := ParseSeqSet(v[0].Text())
	return uids, earlier, err == nil
}

// FetchData is what one FETCH response says about a message. A member the
// server did not send is zero, or nil.
type FetchData struct {
	// Seq is the message sequence number.
	Seq uint32
	// UID is the unique identifier, or 0.
	UID uint32
	// Flags is nil when the response has no FLAGS, and empty when the message
	// has none.
	Flags []string
	// InternalDate is when the server received the message; InternalDateText
	// is the string it sent.
	InternalDate     time.Time
	InternalDateText string
	// Size is RFC822.SIZE, or -1.
	Size int64
	// ModSeq is the modification sequence (RFC 7162), or 0.
	ModSeq uint64
	// EmailID and ThreadID are the object identifiers of RFC 8474.
	EmailID, ThreadID string
	// Envelope is the server's reading of the header.
	Envelope *Envelope
	// Structure is BODYSTRUCTURE, or BODY without a section.
	Structure *BodyStructure
	// Sections are the content items, in the order sent.
	Sections []Section
	// Other holds the items that have no member of their own.
	Other []StatusItem
	// Defects lists what did not have the shape the grammar requires.
	Defects []item.Defect
}

// Section is content of a message as a FETCH response carries it: BODY[...],
// BINARY[...] or one of the RFC822 items.
type Section struct {
	// Name is the item in upper case, such as BODY[1.2]<0>.
	Name string
	// Value is the content as sent: a literal, a quoted string, NIL, or a
	// literal that was skipped or streamed.
	Value Value
}

// Present reports whether the server sent content, which NIL and a skipped or
// streamed literal are not.
func (s Section) Present() bool { return s.Value.isString() }

// Fetch reads a FETCH response.
func (r *Response) Fetch() (*FetchData, bool) {
	if !r.data("FETCH") || !r.HasNumber || len(r.Data) == 0 || r.Data[0].Kind != KindList {
		return nil, false
	}
	d := &FetchData{Seq: r.Number, Size: -1}
	bad := func() {
		if len(d.Defects) == 0 {
			d.Defects = append(d.Defects, item.Defect{Family: Family, Code: DefectUnexpectedShape, Offset: -1})
		}
	}
	list := r.Data[0].List
	if len(list)%2 != 0 {
		bad()
	}
	for i := 0; i < len(list); i += 2 {
		name := upper(list[i].Text())
		if i+1 >= len(list) {
			break
		}
		v := list[i+1]
		switch name {
		case "UID":
			if n, ok := number32(v); ok && n != 0 {
				d.UID = n
			} else {
				bad()
			}
		case "FLAGS":
			if v.Kind == KindList {
				d.Flags = atoms(v.List)
			} else {
				bad()
			}
		case "INTERNALDATE":
			t, ok := parseInternalDate(v.Text())
			if !ok {
				bad()
				break
			}
			d.InternalDate, d.InternalDateText = t, v.Text()
		case "RFC822.SIZE":
			if n, ok := v.Number(); ok && n <= math.MaxInt64 {
				d.Size = int64(n)
			} else {
				bad()
			}
		case "MODSEQ":
			if n, ok := single(v).Number(); ok && v.Kind == KindList {
				d.ModSeq = n
			} else {
				bad()
			}
		case "EMAILID":
			d.EmailID = single(v).Text()
		case "THREADID":
			d.ThreadID = single(v).Text()
		case "ENVELOPE":
			if d.Envelope = parseEnvelope(v); d.Envelope == nil || len(v.List) < envelopeFields {
				bad()
			}
		case "BODYSTRUCTURE", "BODY":
			var ok bool
			if d.Structure, ok = parseStructure(v); !ok {
				bad()
			}
		default:
			if isContentItem(name) {
				d.Sections = append(d.Sections, Section{name, v})
			} else {
				d.Other = append(d.Other, StatusItem{name, v})
			}
		}
	}
	return d, true
}

func isContentItem(name string) bool {
	switch name {
	case "RFC822", "RFC822.HEADER", "RFC822.TEXT":
		return true
	}
	return hasPrefixFold(name, "BODY[") || hasPrefixFold(name, "BINARY[")
}

// single returns the only element of a one-element list.
func single(v Value) Value {
	if len(v.List) == 1 {
		return v.List[0]
	}
	return Value{}
}

const internalDateLayout = "_2-Jan-2006 15:04:05 -0700"

func parseInternalDate(s string) (time.Time, bool) {
	t, err := time.Parse(internalDateLayout, s)
	if err != nil {
		return time.Time{}, false
	}
	// time.Parse may put the time in the local zone; keep the offset sent.
	_, offset := t.Zone()
	return t.In(time.FixedZone("", offset)), true
}
