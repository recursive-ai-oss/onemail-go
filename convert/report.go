package convert

import (
	"slices"

	"recursiveai.org/go/onemail/item"
)

// The families of a [Loss]: the model of the source that holds what was lost.
const (
	// FamilyMAPI names a property of an Outlook item.
	FamilyMAPI item.Family = "mapi"
	// FamilyMIME names a header field or part of a message.
	FamilyMIME item.Family = "mime"
	// FamilyICalendar names a property, parameter or component of iCalendar.
	FamilyICalendar item.Family = "ics"
	// FamilyVCard names a property of a vCard.
	FamilyVCard item.Family = "vcard"
)

// Kind says what became of something a conversion reports.
type Kind uint8

// The kinds.
const (
	// Dropped means nothing of it was carried.
	Dropped Kind = iota + 1
	// Approximated means it was carried in a weaker or different form.
	Approximated
	// Overridden means two sources disagreed and this one was set aside.
	Overridden
	// Internal marks store bookkeeping and values the other side derives
	// again. It is listed so that nothing is silent, and is not a loss of
	// content.
	Internal
)

var kindNames = [...]string{"unknown", "dropped", "approximated", "overridden", "internal"}

// String returns a lower-case name such as "dropped".
func (k Kind) String() string {
	if int(k) >= len(kindNames) {
		return kindNames[0]
	}
	return kindNames[k]
}

// Code names the rule behind a loss, in lower case with hyphens. A code keeps
// its meaning across releases; new ones may be added.
type Code string

// Codes used in either direction.
const (
	// CodeStoreBookkeeping marks identifiers, flags and sizes that belong to
	// the store an item was in.
	CodeStoreBookkeeping Code = "store-bookkeeping"
	// CodeDerivedProperty marks a value that follows from others that were
	// carried.
	CodeDerivedProperty Code = "derived-property"
	// CodeMessageClassNotCarried says the class of the item has no form in the
	// target.
	CodeMessageClassNotCarried Code = "message-class-not-carried"
	// CodeLimitExceeded says that a limit of the conversion left something out.
	CodeLimitExceeded Code = "limit-exceeded"
	// CodeDamagedStructure says that a binary structure was damaged and only
	// part of it could be used.
	CodeDamagedStructure Code = "damaged-structure"
	// CodeMissingTime says a time the target requires is absent.
	CodeMissingTime Code = "missing-time"
)

// Loss is one thing a conversion did not carry as it was.
type Loss struct {
	// Family is the model of the source.
	Family item.Family
	// Name is the property or field. A MAPI property is named by its canonical
	// name such as "PidTagSubject", a named property without one as
	// {set}/"name", and any other tag as 0x followed by its hexadecimal digits.
	Name string
	Kind Kind
	Code Code
	// Reason says the same in words. It is for people and may change.
	Reason string
	// Path says where in the item: "" for the item itself, else such as
	// "recipient", "attachment[2]" or "attachment[0]/message".
	Path string
}

// Report lists what a conversion did not carry, in a stable order and without
// repeats: the same fact about ten recipients is listed once.
type Report []Loss

// ContentLoss reports whether any entry is more than [Internal].
func (r Report) ContentLoss() bool {
	return slices.ContainsFunc(r, func(l Loss) bool { return l.Kind != Internal })
}

type lossKey struct {
	family     item.Family
	name, path string
	kind       Kind
	code       Code
}

// reporter gathers a report without repeats.
type reporter struct {
	out  Report
	seen map[lossKey]bool
}

func (r *reporter) add(l Loss) {
	k := lossKey{l.Family, l.Name, l.Path, l.Kind, l.Code}
	if r.seen[k] {
		return
	}
	if r.seen == nil {
		r.seen = make(map[lossKey]bool)
	}
	r.seen[k] = true
	r.out = append(r.out, l)
}
