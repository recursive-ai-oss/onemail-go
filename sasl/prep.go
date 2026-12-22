package sasl

import (
	"cmp"
	"slices"
	"unicode"
	"unicode/utf8"
)

// maxPrepBytes bounds a name or password that is prepared.
const maxPrepBytes = 4096

// saslPrep prepares a name or password as RFC 4013 describes: non-ASCII spaces
// become spaces, characters "commonly mapped to nothing" are dropped, the text
// is put in Unicode normalisation form KC and prohibited characters are
// refused. The checks for unassigned code points and for mixed text directions
// (RFC 3454 sections 6 and 7) are not made.
func saslPrep(s string) (string, error) {
	if len(s) > maxPrepBytes || !utf8.ValidString(s) {
		return "", ErrCredentials
	}
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
		} else if s[i] < 0x20 || s[i] == 0x7f {
			return "", ErrCredentials
		}
	}
	if ascii {
		return s, nil
	}
	mapped := make([]rune, 0, len(s))
	for _, r := range s {
		switch {
		case r == 0x00ad || r == 0x034f || r == 0x1806 || r >= 0x180b && r <= 0x180d ||
			r >= 0x200b && r <= 0x200d || r == 0x2060 || r >= 0xfe00 && r <= 0xfe0f || r == 0xfeff:
			// RFC 3454 table B.1.
		case r != ' ' && (unicode.Is(unicode.Zs, r) || r == 0x200b):
			mapped = append(mapped, ' ') // table C.1.2
		default:
			mapped = append(mapped, r)
		}
	}
	out := nfkc(mapped)
	for _, r := range out {
		if prohibited(r) {
			return "", ErrCredentials
		}
	}
	return string(out), nil
}

// prohibited reports the characters of RFC 3454 tables C.2 to C.9.
func prohibited(r rune) bool {
	switch {
	case unicode.Is(unicode.Cc, r), unicode.Is(unicode.Co, r), unicode.Is(unicode.Cs, r):
		return true
	case r == 0x06dd || r == 0x070f || r == 0x180e || r >= 0x200c && r <= 0x200f,
		r >= 0x2028 && r <= 0x202e || r >= 0x2060 && r <= 0x2063 || r >= 0x206a && r <= 0x206f,
		r >= 0x2ff0 && r <= 0x2ffb || r == 0x0340 || r == 0x0341 || r == 0xfeff,
		r >= 0xfff9 && r <= 0xfffd || r >= 0x1d173 && r <= 0x1d17a,
		r == 0xe0001 || r >= 0xe0020 && r <= 0xe007f,
		r >= 0xfdd0 && r <= 0xfdef || r&0xfffe == 0xfffe:
		return true
	}
	return false
}

// Hangul syllables are composed and decomposed by arithmetic (Unicode section
// 3.12).
const (
	sBase, lBase, vBase, tBase = 0xac00, 0x1100, 0x1161, 0x11a7
	lCount, vCount, tCount     = 19, 21, 28
	sCount                     = lCount * vCount * tCount
)

func combiningClass(r rune) uint8 {
	i, found := slices.BinarySearchFunc(combiningClasses, r, func(e struct {
		lo, hi rune
		class  uint8
	}, r rune) int {
		switch {
		case e.hi < r:
			return -1
		case e.lo > r:
			return 1
		}
		return 0
	})
	if !found {
		return 0
	}
	return combiningClasses[i].class
}

// nfkc returns in in normalisation form KC (UAX #15).
func nfkc(in []rune) []rune {
	out := make([]rune, 0, len(in))
	for _, r := range in {
		if r >= sBase && r < sBase+sCount {
			s := r - sBase
			out = append(out, lBase+s/(vCount*tCount), vBase+s%(vCount*tCount)/tCount)
			if s%tCount != 0 {
				out = append(out, tBase+s%tCount)
			}
			continue
		}
		i, found := slices.BinarySearchFunc(decompositions, r, func(e struct {
			r              rune
			offset, length uint16
		}, r rune) int {
			return cmp.Compare(e.r, r)
		})
		if !found {
			out = append(out, r)
			continue
		}
		d := decompositions[i]
		out = append(out, decomposed[d.offset:int(d.offset)+int(d.length)]...)
	}

	// Canonical order: each run of combining marks is sorted by class.
	classes := make([]uint8, len(out))
	for i, r := range out {
		classes[i] = combiningClass(r)
	}
	type mark struct {
		r     rune
		class uint8
	}
	for i := 0; i < len(out); {
		if classes[i] == 0 {
			i++
			continue
		}
		j := i
		var run []mark
		for ; j < len(out) && classes[j] != 0; j++ {
			run = append(run, mark{out[j], classes[j]})
		}
		slices.SortStableFunc(run, func(a, b mark) int { return cmp.Compare(a.class, b.class) })
		for k, m := range run {
			out[i+k], classes[i+k] = m.r, m.class
		}
		i = j
	}

	// Composition.
	n, starter := 0, -1
	var last uint8 // class of the last character kept after the starter
	for i, r := range out {
		class := classes[i]
		if starter >= 0 {
			adjacent := n == starter+1
			if adjacent || last < class {
				if c, ok := compose(out[starter], r); ok {
					out[starter] = c
					continue
				}
			}
		}
		if class == 0 {
			starter = n
		}
		last = class
		out[n] = r
		n++
	}
	return out[:n]
}

func compose(a, b rune) (rune, bool) {
	if a >= lBase && a < lBase+lCount && b >= vBase && b < vBase+vCount {
		return sBase + ((a-lBase)*vCount+(b-vBase))*tCount, true
	}
	if a >= sBase && a < sBase+sCount && (a-sBase)%tCount == 0 && b > tBase && b < tBase+tCount {
		return a + b - tBase, true
	}
	i, found := slices.BinarySearchFunc(compositions, [2]rune{a, b}, func(e struct{ a, b, to rune }, k [2]rune) int {
		return cmp.Or(cmp.Compare(e.a, k[0]), cmp.Compare(e.b, k[1]))
	})
	if !found {
		return 0, false
	}
	return compositions[i].to, true
}
