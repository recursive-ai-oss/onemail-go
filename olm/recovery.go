package olm

import (
	"slices"
	"sync"

	"recursiveai.org/go/onearchive/zip"
)

// DamageKind classifies what recovery found wrong with an archive.
type DamageKind uint8

// The kinds of damage.
const (
	// DirectoryUnusable: the zip directory could not be used.
	DirectoryUnusable DamageKind = iota + 1
	// SkippedBytes: bytes that belong to no entry were passed over.
	SkippedBytes
	// DamagedEntry: an entry did not decode, or has a wrong size or checksum.
	DamagedEntry
	// Truncated: the file ends early.
	Truncated
)

var damageNames = [...]string{"unknown", "directory-unusable", "skipped-bytes", "damaged-entry", "truncated"}

// String returns the name of the kind, such as "damaged-entry".
func (k DamageKind) String() string {
	if int(k) >= len(damageNames) {
		return damageNames[0]
	}
	return damageNames[k]
}

// Damage is one thing recovery found wrong.
type Damage struct {
	Kind DamageKind
	// Offset and Length are the range of the file concerned.
	Offset, Length int64
	// Entry is the zip entry concerned, "" if none.
	Entry string
}

type damageLog struct {
	mu   sync.Mutex
	max  int
	own  []Damage
	seen map[Damage]bool
}

func (l *damageLog) add(d Damage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen[d] || len(l.own) >= l.max {
		return
	}
	if l.seen == nil {
		l.seen = map[Damage]bool{}
	}
	l.seen[d] = true
	l.own = append(l.own, d)
}

var zipKinds = map[zip.DamageKind]DamageKind{
	zip.DirectoryUnusable: DirectoryUnusable,
	zip.SkippedBytes:      SkippedBytes,
	zip.DamagedEntry:      DamagedEntry,
	zip.Truncated:         Truncated,
}

// Damage lists what has been found damaged so far. It is empty for a sound
// archive and without [WithRecovery].
func (a *Archive) Damage() []Damage {
	if !a.cfg.recovery {
		return nil
	}
	found := a.zip.Damage()
	cut := map[string]bool{}
	unusable := false
	for _, d := range found {
		switch d.Kind {
		case zip.Truncated:
			cut[d.Name] = d.Name != ""
		case zip.DirectoryUnusable:
			unusable = true
		}
	}
	a.damage.mu.Lock()
	// An entry the file cuts short also fails to decode: that is one damage.
	out := slices.DeleteFunc(slices.Clone(a.damage.own), func(d Damage) bool {
		return d.Kind == DamagedEntry && cut[d.Entry]
	})
	a.damage.mu.Unlock()
	for _, d := range found {
		// A file that ends where its directory should start has lost the
		// directory and nothing else.
		if unusable && d.Kind == zip.Truncated && d.Name == "" && d.Length == 0 {
			continue
		}
		same := func(o Damage) bool { return o.Kind == zipKinds[d.Kind] && o.Entry == d.Name && d.Name != "" }
		if !slices.ContainsFunc(out, same) {
			out = append(out, Damage{Kind: zipKinds[d.Kind], Offset: d.Offset, Length: d.Length, Entry: d.Name})
		}
	}
	return out
}

func (a *Archive) noteDamage() {
	if a.cfg.recovery && len(a.zip.Damage()) > 0 {
		a.log.add(DefectArchiveRecovered, "")
	}
}

// damagedEntry reports whether recovery found the named entry damaged.
func (a *Archive) damagedEntry(name string) bool {
	return slices.ContainsFunc(a.Damage(), func(d Damage) bool { return d.Entry == name })
}
