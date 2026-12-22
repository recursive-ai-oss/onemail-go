package item

import "slices"

// The families of a [Loss]: the model of the source that holds what was not
// carried.
const (
	// FamilyMAPI names a property of an Outlook item.
	FamilyMAPI Family = "mapi"
	// FamilyMIME names a header field or part of a message.
	FamilyMIME Family = "mime"
	// FamilyICalendar names a property, parameter or component of iCalendar.
	FamilyICalendar Family = "ics"
	// FamilyVCard names a property of a vCard.
	FamilyVCard Family = "vcard"
)

// LossKind says what became of something a [Loss] names.
type LossKind uint8

// The kinds.
const (
	// LossDropped means nothing of it was carried.
	LossDropped LossKind = iota + 1
	// LossApproximated means it was carried in a weaker or different form.
	LossApproximated
	// LossOverridden means two sources disagreed and this one was set aside.
	LossOverridden
	// LossInternal marks store bookkeeping and values the other side derives
	// again. It is listed so that nothing is silent, and is not a loss of
	// content.
	LossInternal
)

var lossKindNames = [...]string{"unknown", "dropped", "approximated", "overridden", "internal"}

// String returns a lower-case name such as "dropped".
func (k LossKind) String() string {
	if int(k) >= len(lossKindNames) {
		return lossKindNames[0]
	}
	return lossKindNames[k]
}

// Loss is one thing that making something from an item did not carry as it was:
// a conversion, a reply or a forward.
type Loss struct {
	// Family is the model of the source.
	Family Family
	// Name is the property or field. A MAPI property is named by its canonical
	// name such as "PidTagSubject", a named property without one as
	// {set}/"name", and any other tag as 0x followed by its hexadecimal digits.
	Name string
	Kind LossKind
	// Code names the rule behind the loss. Each package that reports losses
	// declares its codes.
	Code Code
	// Reason says the same in words. It is for people and may change.
	Reason string
	// Path says where in the item: "" for the item itself, else such as
	// "recipient", "attachment[2]" or "attachment[0]/message".
	Path string
	// Count is how often it happened, where one entry stands for many places
	// (the JSON and XML forms of package contentline); 0 where it is not
	// counted.
	Count int
}

// LossReport lists what was not carried, in a stable order and without repeats:
// the same fact about ten recipients is listed once. A nil report means nothing
// was lost.
type LossReport []Loss

// ContentLoss reports whether any entry is more than [LossInternal].
func (r LossReport) ContentLoss() bool {
	return slices.ContainsFunc(r, func(l Loss) bool { return l.Kind != LossInternal })
}
