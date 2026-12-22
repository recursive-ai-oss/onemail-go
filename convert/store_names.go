package convert

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Folder names and subjects come from hostile mail, and become file names.

const (
	maxSegment = 80 // bytes of one folder name
	maxSubject = 60
	maxDepth   = 32 // deeper folders are joined into one
	// maxPath bounds the folders of a file's path below the destination, within
	// what systems with short path limits accept.
	maxPath = 600
)

// safeName makes one path element that every common file system accepts: no
// separators, no control or invisible characters, no leading or trailing dot
// or space, no device name of Windows, and at most limit bytes. It returns ""
// only for "".
func safeName(s string, limit int) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == utf8.RuneError, unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Zl, r),
			unicode.Is(unicode.Zp, r), strings.ContainsRune(`<>:"/\|?*`, r):
			r = '_'
		}
		if b.Len()+utf8.RuneLen(r) > limit {
			break
		}
		b.WriteRune(r)
	}
	name := strings.TrimRight(b.String(), ". ")
	name = strings.TrimLeft(name, " ")
	if strings.HasPrefix(name, ".") {
		name = "_" + name[1:]
	}
	if name == "" {
		return "_"
	}
	if deviceName(name) {
		name = "_" + name
	}
	return name
}

// deviceName reports the names Windows keeps for devices, with or without an
// extension.
func deviceName(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(stem) < 4 || (stem[:3] != "COM" && stem[:3] != "LPT") {
		return false
	}
	switch stem[3:] {
	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
		return true
	}
	return false
}

// fold is what two names that a file system may take for one have in common.
func fold(s string) string {
	return strings.Map(func(r rune) rune { return unicode.ToLower(unicode.ToUpper(r)) }, s)
}

// The extensions of the files a conversion writes, which no folder may carry.
var ownExtensions = []string{".eml", ".emlx", ".mbox", ".msg", ".tnef", ".ics", ".vcf", ".jcal", ".jcard", ".xcal", ".xcard"}

// folderNames gives every source folder its own name in the destination.
type folderNames struct {
	sep      string // between levels
	noDots   bool   // a dot separates levels in the destination
	suffix   string // appended to every level
	reserved []string
	limit    int // bytes of a whole name, 0 for no limit

	seen map[string]folderName // by source path
	used map[string]bool       // by folded destination path
	next map[string]int        // the number to try after a name that is taken
}

type folderName struct {
	path    string
	changed bool
}

func (n *folderNames) get(folder []string) folderName {
	if len(folder) > maxDepth {
		folder = append(slices.Clone(folder[:maxDepth-1]), strings.Join(folder[maxDepth-1:], "_"))
	}
	if n.seen == nil {
		n.seen, n.used, n.next = map[string]folderName{}, map[string]bool{}, map[string]int{}
		for _, r := range n.reserved {
			n.used[fold(r)] = true
		}
	}
	var at folderName
	key := ""
	for _, part := range folder {
		key += "\x00" + part
		next, ok := n.seen[key]
		if !ok {
			next = n.child(at, part)
			n.seen[key] = next
		}
		at = next
	}
	return at
}

func (n *folderNames) child(parent folderName, part string) folderName {
	name := part
	if n.noDots {
		name = strings.ReplaceAll(name, ".", "_")
	}
	name = safeName(name, maxSegment)
	if name == "" {
		name = "_"
	}
	for _, ext := range ownExtensions {
		if !n.noDots && len(name) >= len(ext) && strings.EqualFold(name[len(name)-len(ext):], ext) {
			name += "_"
			break
		}
	}
	prefix := ""
	if parent.path != "" {
		prefix = parent.path + cmp.Or(n.sep, "/")
	}
	if n.limit > 0 && len(prefix)+len(name) > n.limit {
		// Too long a name for one directory: the folders past the limit share
		// their parent's, told apart by number.
		prefix, name = "", "folder"
	}
	candidate := prefix + name + n.suffix
	// Hostile mail may hold any number of folders of one name, so the search
	// goes on where it last ended.
	for base := fold(candidate); n.used[fold(candidate)]; n.next[base]++ {
		candidate = fmt.Sprintf("%s%s-%d%s", prefix, name, n.next[base]+2, n.suffix)
	}
	n.used[fold(candidate)] = true
	want := part + n.suffix
	if parent.path != "" {
		want = parent.path + cmp.Or(n.sep, "/") + want
	}
	return folderName{candidate, parent.changed || candidate != want}
}
