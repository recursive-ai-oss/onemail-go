package maildir

import (
	"runtime"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// Name is a Maildir file name taken apart.
type Name struct {
	// Unique is the part that identifies the message for as long as it lives.
	Unique string
	// Flags are those of the letters D F P R S T. item.FlagRecent is not one
	// of them: it says that a file is in new.
	Flags item.Flags
	// KeywordLetters are the letters a to z, Dovecot's keyword slots, and
	// OtherFlags the letters with no meaning here.
	KeywordLetters, OtherFlags string
	// Extra is what follows a comma after the flags.
	Extra string
	// Info is all that follows the separator, "" when there is none.
	Info string
	// Size and VirtualSize are Dovecot's ",S=" and ",W=" fields of the unique
	// part, -1 when absent.
	Size, VirtualSize int64

	Defects []item.Defect
}

// The standard flags in the order of their letters.
const flagLetters = "DFPRST"

var letterFlags = [len(flagLetters)]item.Flags{
	item.FlagDraft, item.FlagFlagged, item.FlagForwarded, item.FlagAnswered, item.FlagSeen, item.FlagDeleted,
}

// defaultSeparator is ";" on Windows, whose file names cannot hold ":".
func defaultSeparator() byte {
	if runtime.GOOS == "windows" {
		return ';'
	}
	return ':'
}

// ParseName reads a file name. A ":" separates the unique part from the info;
// without one, so does a ";" followed by "2,".
func ParseName(name string) Name {
	n := Name{Unique: name, Size: -1, VirtualSize: -1}
	i := strings.IndexByte(name, ':')
	if i < 0 {
		i = strings.Index(name, ";2,")
	}
	if i >= 0 {
		n.Unique, n.Info = name[:i], name[i+1:]
	}
	for _, field := range strings.Split(n.Unique, ",") {
		if v, ok := strings.CutPrefix(field, "S="); ok {
			n.Size = sizeField(v)
		} else if v, ok := strings.CutPrefix(field, "W="); ok {
			n.VirtualSize = sizeField(v)
		}
	}
	report := func(code item.Code) {
		n.Defects = append(n.Defects, item.Defect{Family: Family, Code: code, Offset: -1})
	}
	if i < 0 {
		return n
	}
	flags, ok := strings.CutPrefix(n.Info, "2,")
	if !ok {
		report(DefectUnrecognisedFileName)
		return n
	}
	flags, n.Extra, _ = strings.Cut(flags, ",")
	var keywords, other []byte
	unsorted := false
	for j := 0; j < len(flags); j++ {
		c := flags[j]
		unsorted = unsorted || j > 0 && c <= flags[j-1]
		switch k := strings.IndexByte(flagLetters, c); {
		case k >= 0:
			n.Flags |= letterFlags[k]
		case c >= 'a' && c <= 'z':
			keywords = append(keywords, c)
		default:
			other = append(other, c)
		}
	}
	slices.Sort(keywords)
	n.KeywordLetters, n.OtherFlags = string(slices.Compact(keywords)), string(other)
	if unsorted {
		report(DefectUnsortedFlags)
	}
	return n
}

func sizeField(v string) int64 {
	n, err := strconv.ParseUint(v, 10, 63)
	if err != nil {
		return -1
	}
	return int64(n)
}

func (n Name) letters() string {
	b := []byte(n.KeywordLetters + n.OtherFlags)
	for i, f := range letterFlags {
		if n.Flags.Has(f) {
			b = append(b, flagLetters[i])
		}
	}
	// The specification requires ASCII order.
	slices.Sort(b)
	return string(slices.Compact(b))
}

// Format builds the file name from Unique, Flags, KeywordLetters, OtherFlags
// and Extra, with the letters in ASCII order. The info part is left out when
// there is nothing to put in it. A separator of 0 is the platform's: ";" on
// Windows, ":" elsewhere. The parts are not checked.
func (n Name) Format(separator byte) string {
	if n.letters() == "" && n.Extra == "" {
		return n.Unique
	}
	return n.withInfo(separator)
}

// withInfo formats a name that has an info part, as every name in cur does.
func (n Name) withInfo(separator byte) string {
	if separator == 0 {
		separator = defaultSeparator()
	}
	s := n.Unique + string(rune(separator)) + "2," + n.letters()
	if n.Extra != "" {
		s += "," + n.Extra
	}
	return s
}
