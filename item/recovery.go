package item

// RecoveryStatus says how far a recovered item can be trusted.
type RecoveryStatus string

// The statuses. A format uses those that apply to it.
const (
	// RecoveredLive is an item the container's own structure reaches and
	// lists, all of which reads back.
	RecoveredLive RecoveryStatus = "live"
	// RecoveredSoftDeleted is an item still in the container's index that its
	// folder no longer lists, or whose folder is gone.
	RecoveredSoftDeleted RecoveryStatus = "soft-deleted"
	// RecoveredOrphaned is an item nothing in the live structure reaches.
	RecoveredOrphaned RecoveryStatus = "orphaned"
	// RecoveredFreeSpace is an item read from space the container has freed.
	RecoveredFreeSpace RecoveryStatus = "free-space"
	// RecoveredPartial is an item of which something is missing, or may be.
	RecoveredPartial RecoveryStatus = "partial"
)

// Range is a run of bytes of a source file.
type Range struct {
	Offset int64 `json:"offset"`
	Length int64 `json:"length"`
}

// Recovery says where an item got out of a damaged container, or out of what
// was deleted from one, came from and how far to trust it. It is found in
// [Provenance] and is nil for an item read the ordinary way.
type Recovery struct {
	Status RecoveryStatus
	// Reason is one line for reports.
	Reason string
	// Ranges are the bytes of the source the item was read from and Lost those
	// that held part of it and could not be read, both sorted and merged. Both
	// are nil where the reader cannot tell which bytes it used; something lost
	// with no known place has no range.
	Ranges, Lost []Range
	// Defects qualifies the status. Offsets are positions in the source.
	Defects []Defect
}
