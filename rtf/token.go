package rtf

import (
	"math"

	"recursiveai.org/go/onemail/item"
)

// TokenKind is the lexical kind of a [Token].
type TokenKind uint8

// The kinds of token.
const (
	// GroupStart is "{".
	GroupStart TokenKind = iota + 1
	// GroupEnd is "}".
	GroupEnd
	// ControlWord is a backslash, letters, an optional signed number and one
	// optional space that belongs to the word.
	ControlWord
	// ControlSymbol is a backslash and one other byte.
	ControlSymbol
	// HexEscape is \'hh, one byte of text.
	HexEscape
	// Text is a run of literal bytes.
	Text
	// Binary is the data after \binN, not parsed.
	Binary
)

var kindNames = [...]string{"invalid", "group-start", "group-end", "control-word", "control-symbol", "hex-escape", "text", "binary"}

// String returns the lower-case hyphenated name of the kind.
func (k TokenKind) String() string {
	if int(k) >= len(kindNames) {
		k = 0
	}
	return kindNames[k]
}

// Token is one lexical token. Its slices point into the input.
type Token struct {
	Kind TokenKind
	// Start and End are the token's byte range in the input.
	Start, End int
	// Name is the letters of a control word or the byte of a control symbol.
	Name []byte
	// Param is the number of a control word; HasParam says it has one.
	Param    int32
	HasParam bool
	// Value is the byte of a hex escape.
	Value byte
	// Data is the bytes of a text or binary token.
	Data []byte
}

// Tokenizer splits RTF into tokens. It knows nothing of destinations, code
// pages or \u: those belong to its caller. CR and LF between tokens are
// skipped, as RTF requires.
type Tokenizer struct {
	data            []byte
	pos             int
	depth, maxDepth int
	// binary is the length stated by a \bin just read, or 0.
	binary, binaryAt int
	done             bool
	defects          defects
}

// NewTokenizer returns a tokenizer over data. Only MaxGroupDepth and
// MaxDefects of the limits apply.
func NewTokenizer(data []byte, opts ...Option) *Tokenizer {
	o := newOptions(opts)
	t := newTokenizer(data, &o)
	return &t
}

func newTokenizer(data []byte, o *options) Tokenizer {
	return Tokenizer{data: data, maxDepth: o.limits.MaxGroupDepth, defects: defects{max: o.limits.MaxDefects}}
}

// Defects returns what has been found wrong in the input read so far.
func (t *Tokenizer) Defects() []item.Defect { return t.defects.list }

// Next returns the next token, and false at the end of the input or where
// reading stops at the nesting limit.
func (t *Tokenizer) Next() (Token, bool) {
	if t.done {
		return Token{}, false
	}
	data := t.data
	if n := t.binary; n > 0 {
		t.binary = 0
		if n > len(data)-t.pos {
			n = len(data) - t.pos
			t.defects.add(DefectBinaryDataTruncated, t.binaryAt)
		}
		if n > 0 {
			start := t.pos
			t.pos += n
			return Token{Kind: Binary, Start: start, End: t.pos, Data: data[start:t.pos]}, true
		}
	}
	for t.pos < len(data) && (data[t.pos] == '\r' || data[t.pos] == '\n') {
		t.pos++
	}
	start := t.pos
	if start >= len(data) {
		t.done = true
		if t.depth > 0 {
			t.defects.add(DefectUnclosedGroups, len(data))
		}
		return Token{}, false
	}
	tok := Token{Start: start}
	switch data[start] {
	case '{':
		if t.depth >= t.maxDepth {
			t.done = true
			t.defects.add(DefectNestingLimitExceeded, start)
			return Token{}, false
		}
		t.depth++
		t.pos++
		tok.Kind = GroupStart
	case '}':
		if t.depth == 0 {
			t.defects.add(DefectUnbalancedGroupEnd, start)
		} else {
			t.depth--
		}
		t.pos++
		tok.Kind = GroupEnd
	case '\\':
		if start+1 >= len(data) {
			t.defects.add(DefectTruncatedToken, start)
			t.pos = len(data)
			return t.Next()
		}
		c := data[start+1]
		switch {
		case isLetter(c):
			t.word(&tok)
		case c == '\'':
			t.pos = start + 2
			if len(data)-t.pos >= 2 {
				hi, lo := unhex(data[t.pos]), unhex(data[t.pos+1])
				if hi >= 0 && lo >= 0 {
					t.pos += 2
					tok.Kind, tok.Value = HexEscape, byte(hi<<4|lo)
					break
				}
				t.defects.add(DefectInvalidHexEscape, start)
			} else {
				t.defects.add(DefectTruncatedToken, start)
			}
			tok.Kind, tok.Name = ControlSymbol, data[start+1:start+2]
		default:
			t.pos = start + 2
			tok.Kind, tok.Name = ControlSymbol, data[start+1:start+2]
		}
	default:
		n := 1
		for start+n < len(data) && !isDelimiter(data[start+n]) {
			n++
		}
		t.pos = start + n
		tok.Kind, tok.Data = Text, data[start:t.pos]
	}
	tok.End = t.pos
	return tok, true
}

func isDelimiter(c byte) bool { return c == '\\' || c == '{' || c == '}' || c == '\r' || c == '\n' }

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func unhex(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10
	}
	return -1
}

// word reads the control word that starts at tok.Start.
func (t *Tokenizer) word(tok *Token) {
	data := t.data
	i := tok.Start + 1
	for i < len(data) && isLetter(data[i]) {
		i++
	}
	tok.Kind, tok.Name = ControlWord, data[tok.Start+1:i]
	sign := int64(1)
	if i+1 < len(data) && data[i] == '-' && isDigit(data[i+1]) {
		sign = -1
		i++
	}
	if i < len(data) && isDigit(data[i]) {
		var v int64
		for ; i < len(data) && isDigit(data[i]); i++ {
			if v <= math.MaxInt32+1 {
				v = v*10 + int64(data[i]-'0')
			}
		}
		v *= sign
		if v > math.MaxInt32 || v < math.MinInt32 {
			t.defects.add(DefectParameterOverflow, tok.Start)
			v = max(min(v, math.MaxInt32), math.MinInt32)
		}
		tok.Param, tok.HasParam = int32(v), true
	}
	if i < len(data) && data[i] == ' ' {
		i++
	}
	t.pos = i
	if tok.HasParam && tok.Param > 0 && string(tok.Name) == "bin" {
		t.binary, t.binaryAt = int(tok.Param), tok.Start
	}
}
