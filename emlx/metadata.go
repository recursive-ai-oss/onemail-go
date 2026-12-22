package emlx

import (
	"math"
	"strconv"
	"time"

	"recursiveai.org/go/onemail/item"
)

// Metadata is what the property list of a file says.
type Metadata struct {
	// FlagWord is Mail's flag word, and HasFlagWord whether the list has one.
	// [FlagsFromWord] gives the flags in it that every store shares.
	FlagWord    uint64
	HasFlagWord bool
	// DateSent and DateReceived are in UTC, zero when absent.
	DateSent, DateReceived time.Time
	// RemoteID is the message's identifier on its server, "" when absent.
	RemoteID string
	// ConversationID groups a thread, and HasConversationID says whether it
	// is present.
	ConversationID    int64
	HasConversationID bool
	// Values is the whole property list, nil when there is none.
	Values map[string]any
}

// The bits of Mail's flag word that have a store-neutral meaning.
var flagBits = []struct {
	bit  uint64
	flag item.Flags
}{
	{1 << 0, item.FlagSeen}, {1 << 1, item.FlagDeleted}, {1 << 2, item.FlagAnswered},
	{1 << 4, item.FlagFlagged}, {1 << 6, item.FlagDraft}, {1 << 8, item.FlagForwarded},
}

// FlagsFromWord returns the flags set in Mail's flag word.
func FlagsFromWord(word uint64) item.Flags {
	var f item.Flags
	for _, b := range flagBits {
		if word&b.bit != 0 {
			f |= b.flag
		}
	}
	return f
}

// WordFromFlags returns the flag word with the bits of f set. item.FlagRecent
// has none.
func WordFromFlags(f item.Flags) uint64 {
	var word uint64
	for _, b := range flagBits {
		if f.Has(b.flag) {
			word |= b.bit
		}
	}
	return word
}

func metadata(values map[string]any) Metadata {
	m := Metadata{Values: values}
	switch v := values["flags"].(type) {
	case int64:
		m.FlagWord, m.HasFlagWord = uint64(v), true
	case uint64:
		m.FlagWord, m.HasFlagWord = v, true
	}
	m.DateSent = mailTime(values["date-sent"])
	m.DateReceived = mailTime(values["date-received"])
	switch v := values["remote-id"].(type) {
	case string:
		m.RemoteID = v
	case int64:
		m.RemoteID = strconv.FormatInt(v, 10)
	}
	if v, ok := values["conversation-id"].(int64); ok {
		m.ConversationID, m.HasConversationID = v, true
	}
	return m
}

// mailTime reads a number as Unix seconds from a thousand million up, and as
// seconds since 2001, Apple's epoch, below that.
func mailTime(v any) time.Time {
	var s float64
	switch v := v.(type) {
	case int64:
		s = float64(v)
	case float64:
		s = v
	case time.Time:
		return v
	default:
		return time.Time{}
	}
	const appleEpoch = 978_307_200
	if math.IsNaN(s) || s <= 0 || s > 2.5e11 {
		return time.Time{}
	}
	if s < 1e9 {
		s += appleEpoch
	}
	whole, frac := math.Modf(s)
	return time.Unix(int64(whole), int64(frac*1e9)).UTC()
}
