package item

import "strings"

// Flags is the state a mail store keeps about a message, in terms common to all
// stores. A store gives the ones it records; an unset flag may mean that the
// store has no such state. What only one format records stays with that format's
// package.
type Flags uint16

// The flags.
const (
	// FlagSeen: the message has been read.
	FlagSeen Flags = 1 << iota
	// FlagAnswered: it has been replied to.
	FlagAnswered
	// FlagFlagged: the user marked it for attention.
	FlagFlagged
	// FlagDraft: it is unsent and still being written.
	FlagDraft
	// FlagForwarded: it has been forwarded.
	FlagForwarded
	// FlagDeleted: it is marked for removal but still stored.
	FlagDeleted
	// FlagRecent: it has arrived and no mail program has yet taken notice of
	// it, as in the new directory of a Maildir.
	FlagRecent
)

var flagNames = [...]string{"seen", "answered", "flagged", "draft", "forwarded", "deleted", "recent"}

// Has reports whether every flag in g is set.
func (f Flags) Has(g Flags) bool { return f&g == g }

// String returns the names of the flags that are set, in the order they are
// declared, joined by "|", such as "seen|flagged". It is "" when none is set.
func (f Flags) String() string {
	var names []string
	for i, name := range flagNames {
		if f&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return strings.Join(names, "|")
}
