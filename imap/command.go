package imap

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
)

// LiteralMode says how a literal is announced (RFC 7888).
type LiteralMode uint8

const (
	// LiteralAuto sends {n+} without waiting when the server offers LITERAL+,
	// or LITERAL- and the literal is at most 4096 bytes, and {n} otherwise.
	LiteralAuto LiteralMode = iota
	// LiteralSynchronizing sends {n} and waits for the server's go-ahead.
	LiteralSynchronizing
	// LiteralNonSynchronizing sends {n+} whatever the server offers.
	LiteralNonSynchronizing
)

// maxQuoted is the longest string sent quoted; longer ones go as literals, so
// that they do not run into a server's line limit.
const maxQuoted = 1000

type partKind uint8

const (
	partText partKind = iota // sent as given
	partAstring
	partQuoted
	partMailbox
	partLiteral
	partOpen
	partClose
)

type part struct {
	kind   partKind
	text   string
	r      io.Reader
	size   int64
	mode   LiteralMode
	secret bool
	binary bool // ~{n}
}

// Command is a command being built: a name and typed arguments. Each method
// checks its argument, so that a value cannot end the command or start another
// one; spaces are placed automatically. The first bad argument is remembered
// and reported by Err and by the methods that send the command, before anything
// is written.
type Command struct {
	name  string
	tag   string
	parts []part
	err   error
}

// NewCommand starts a command. The name is one or more words, such as "UID
// FETCH".
func NewCommand(name string) *Command {
	c := &Command{name: name}
	for _, w := range strings.Split(name, " ") {
		if !isWord(w) {
			c.fail("not a command name")
		}
	}
	return c
}

// SetTag gives the command a tag of the caller's own. By default the
// connection numbers its commands.
func (c *Command) SetTag(tag string) *Command {
	if !isWord(tag) || strings.ContainsRune(tag, '+') || tag == "*" {
		return c.fail("not a tag")
	}
	c.tag = tag
	return c
}

// Name returns the command's name.
func (c *Command) Name() string { return c.name }

// Err returns the first argument error, which matches ErrArgument.
func (c *Command) Err() error { return c.err }

func (c *Command) fail(why string) *Command {
	if c.err == nil {
		c.err = argumentError(why)
	}
	return c
}

func (c *Command) add(p part) *Command {
	c.parts = append(c.parts, p)
	return c
}

// isWord reports whether s can be sent bare: printable ASCII without the
// characters that would open a list, a string or a literal.
func isWord(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c >= 0x7f || c == '(' || c == ')' || c == '{' || c == '"' {
			return false
		}
	}
	return true
}

// isAtom reports whether s is an atom of RFC 9051 section 9, "]" allowed
// (ASTRING-CHAR).
func isAtom(s string) bool {
	return isWord(s) && !strings.ContainsAny(s, `%*\`)
}

// Atom adds a bare word, such as a keyword or BODY[1].
func (c *Command) Atom(s string) *Command {
	if !isWord(s) {
		return c.fail("not an atom")
	}
	return c.add(part{kind: partText, text: s})
}

// Number adds a number.
func (c *Command) Number(n uint64) *Command {
	return c.add(part{kind: partText, text: strconv.FormatUint(n, 10)})
}

// Set adds a sequence set.
func (c *Command) Set(s SeqSet) *Command {
	if !s.valid() {
		return c.fail("empty or invalid sequence set")
	}
	return c.add(part{kind: partText, text: s.String()})
}

// String adds a string (astring), sent bare, quoted or as a literal as its
// content requires. NUL cannot be sent.
func (c *Command) String(s string) *Command { return c.str(partAstring, s, false) }

// Secret is String for a value the trace must not show.
func (c *Command) Secret(s string) *Command { return c.str(partAstring, s, true) }

// Quoted adds a quoted string, or a literal when it cannot be quoted.
func (c *Command) Quoted(s string) *Command { return c.str(partQuoted, s, false) }

// Mailbox adds a mailbox name, in modified UTF-7 unless the connection has
// UTF-8 enabled.
func (c *Command) Mailbox(name string) *Command {
	if !utf8.ValidString(name) {
		return c.fail("mailbox name is not UTF-8")
	}
	return c.str(partMailbox, name, false)
}

func (c *Command) str(kind partKind, s string, secret bool) *Command {
	if strings.IndexByte(s, 0) >= 0 {
		return c.fail("string holds NUL")
	}
	return c.add(part{kind: kind, text: s, secret: secret})
}

// Flags adds a parenthesised list of flags and keywords.
func (c *Command) Flags(flags ...string) *Command {
	for _, f := range flags {
		if !isFlag(f) {
			return c.fail("not a flag")
		}
	}
	return c.add(part{kind: partText, text: "(" + strings.Join(flags, " ") + ")"})
}

func isFlag(f string) bool {
	f = strings.TrimPrefix(f, `\`)
	return isAtom(f) && !strings.ContainsRune(f, ']')
}

// Open adds "(".
func (c *Command) Open() *Command { return c.add(part{kind: partOpen}) }

// Close adds ")".
func (c *Command) Close() *Command { return c.add(part{kind: partClose}) }

// Literal adds data as a literal. Data holding NUL is sent as a literal8
// (~{n}), which the server must support (RFC 3516).
func (c *Command) Literal(data []byte, mode LiteralMode) *Command {
	return c.add(part{kind: partLiteral, r: bytes.NewReader(data), size: int64(len(data)), mode: mode,
		binary: bytes.IndexByte(data, 0) >= 0})
}

// LiteralReader adds a literal of size bytes read from r while the command is
// sent; the bytes are not checked. If r ends early the connection is unusable.
// The bytes are not examined: they must hold no NUL.
func (c *Command) LiteralReader(r io.Reader, size int64, mode LiteralMode) *Command {
	if size < 0 {
		return c.fail("negative literal size")
	}
	return c.add(part{kind: partLiteral, r: r, size: size, mode: mode})
}

// Raw adds syntax the other methods do not cover, as given. Keeping it valid is
// the caller's business; a line break or NUL is still refused.
func (c *Command) Raw(s string) *Command {
	if strings.ContainsAny(s, "\r\n\x00") {
		return c.fail("raw text holds a line break or NUL")
	}
	return c.add(part{kind: partText, text: s})
}

// segment is a piece of an encoded command: text, then the bytes of a literal
// announced at its end.
type segment struct {
	text    []byte
	secrets [][2]int // ranges of text to hide from a trace
	literal io.Reader
	size    int64
	sync    bool // wait for a continuation before the literal
	secret  bool // the literal is hidden
}

// encoding is what the connection knows that changes how a command is written.
type encoding struct {
	utf8                    bool
	literalPlus, literalMin bool
	mode                    LiteralMode
}

// encode writes the command with its tag.
func (c *Command) encode(tag string, e encoding) ([]segment, error) {
	if c.err != nil {
		return nil, c.err
	}
	var segs []segment
	cur := segment{text: []byte(tag + " " + c.name)}
	space := true
	literal := func(r io.Reader, size int64, mode LiteralMode, binary, secret bool) {
		if mode == LiteralAuto {
			mode = e.mode
		}
		plus := mode == LiteralNonSynchronizing ||
			mode == LiteralAuto && (e.literalPlus || e.literalMin && size <= 4096)
		if binary {
			cur.text = append(cur.text, '~')
		}
		cur.text = append(cur.text, '{')
		cur.text = strconv.AppendInt(cur.text, size, 10)
		if plus {
			cur.text = append(cur.text, '+')
		}
		cur.text = append(cur.text, "}\r\n"...)
		cur.literal, cur.size, cur.sync, cur.secret = r, size, !plus, secret
		segs = append(segs, cur)
		cur = segment{}
	}
	for _, p := range c.parts {
		if space && p.kind != partClose {
			cur.text = append(cur.text, ' ')
		}
		space = p.kind != partOpen
		switch p.kind {
		case partOpen:
			cur.text = append(cur.text, '(')
		case partClose:
			cur.text = append(cur.text, ')')
		case partText:
			cur.text = append(cur.text, p.text...)
		case partLiteral:
			literal(p.r, p.size, p.mode, p.binary, p.secret)
		default:
			s, kind := p.text, p.kind
			if kind == partMailbox {
				if !e.utf8 {
					s = string(charset.EncodeModifiedUTF7(s))
				}
				kind = partAstring
			}
			start := len(cur.text)
			switch {
			case !quotable(s, e.utf8):
				literal(strings.NewReader(s), int64(len(s)), LiteralAuto, false, p.secret)
				continue
			case kind == partAstring && isAtom(s) && !equalFold(s, "NIL"):
				cur.text = append(cur.text, s...)
			default:
				cur.text = append(cur.text, '"')
				for i := 0; i < len(s); i++ {
					if s[i] == '"' || s[i] == '\\' {
						cur.text = append(cur.text, '\\')
					}
					cur.text = append(cur.text, s[i])
				}
				cur.text = append(cur.text, '"')
			}
			if p.secret {
				cur.secrets = append(cur.secrets, [2]int{start, len(cur.text)})
			}
		}
	}
	cur.text = append(cur.text, "\r\n"...)
	return append(segs, cur), nil
}

func quotable(s string, utf8Enabled bool) bool {
	if len(s) > maxQuoted {
		return false
	}
	ascii := true
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\r' || c == '\n':
			return false
		case c >= 0x80:
			ascii = false
		}
	}
	return ascii || utf8Enabled && utf8.ValidString(s)
}
