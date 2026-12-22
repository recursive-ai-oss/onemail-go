package item

import "time"

// Date is a point in time as an item records it.
type Date struct {
	// Time holds the wall clock time as written, in a fixed zone with the
	// stated offset. When the source states no usable zone it is in UTC.
	Time time.Time
	// ZoneKnown is false when the source states no zone, or one that says the
	// zone is unknown (RFC 5322 section 3.3, "-0000").
	ZoneKnown bool
}

// DateSource says which of an item's dates is meant.
type DateSource uint8

// The sources.
const (
	// DateHeader is the date written by the author: a Date header field.
	DateHeader DateSource = iota + 1
	// DateDelivery is when a server or store received the item.
	DateDelivery
	// DateClientSubmit is when the author's client submitted the item.
	DateClientSubmit
	// DateCreation is when the stored object was created.
	DateCreation
)

var sourceNames = [...]string{"unknown", "date-header", "delivery", "client-submit", "creation"}

// String returns the lower-case name of the source, such as "client-submit".
func (s DateSource) String() string {
	if int(s) >= len(sourceNames) {
		return sourceNames[0]
	}
	return sourceNames[s]
}
