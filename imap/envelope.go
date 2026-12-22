package imap

import "strconv"

// Address is one address of an envelope, with the strings as the server sent
// them. A group (RFC 9051 section 7.5.2) is a GroupStart entry with the group's
// name in Mailbox, its members, then a GroupEnd entry.
type Address struct {
	Name, Route, Mailbox, Host string
	GroupStart, GroupEnd       bool
}

// Envelope is the server's reading of a message's header. Encoded words are
// not decoded; eml.DecodeWords does that.
type Envelope struct {
	Date, Subject                      string
	From, Sender, ReplyTo, To, Cc, Bcc []Address
	InReplyTo, MessageID               string
	// Fields is the list as sent, which tells NIL from an empty string.
	Fields []Value
}

// envelopeFields is the number of fields RFC 9051 gives an envelope.
const envelopeFields = 10

// parseEnvelope reads what there is of an envelope; nil when v is not a list.
func parseEnvelope(v Value) *Envelope {
	if v.Kind != KindList {
		return nil
	}
	var f [envelopeFields]Value
	copy(f[:], v.List)
	return &Envelope{Fields: v.List,
		Date: f[0].Text(), Subject: f[1].Text(),
		From: parseAddressList(f[2]), Sender: parseAddressList(f[3]), ReplyTo: parseAddressList(f[4]),
		To: parseAddressList(f[5]), Cc: parseAddressList(f[6]), Bcc: parseAddressList(f[7]),
		InReplyTo: f[8].Text(), MessageID: f[9].Text(),
	}
}

func parseAddressList(v Value) []Address {
	var out []Address
	for _, a := range v.List {
		if len(a.List) < 4 {
			continue
		}
		f := a.List
		out = append(out, Address{
			Name: f[0].Text(), Route: f[1].Text(), Mailbox: f[2].Text(), Host: f[3].Text(),
			GroupStart: f[3].IsNil() && !f[2].IsNil(),
			GroupEnd:   f[3].IsNil() && f[2].IsNil(),
		})
	}
	return out
}

// Parameter is a name and value of a body structure; the name is in lower case.
type Parameter struct{ Name, Value string }

// Disposition is the Content-Disposition of a part.
type Disposition struct {
	// Type is in lower case.
	Type   string
	Params []Parameter
}

// BodyStructure is the MIME tree as the server describes it.
type BodyStructure struct {
	// Type and Subtype are in lower case.
	Type, Subtype string
	// Section numbers the part for BODY[...] (RFC 9051 section 6.4.5). It is
	// empty for a multipart at the root.
	Section string
	Params  []Parameter
	// ID, Description, Encoding, Size, Lines and MD5 describe a part that is
	// not a multipart. Lines is -1 where the type has no line count.
	ID, Description, Encoding string
	Size, Lines               int64
	MD5                       string
	Disposition               *Disposition
	Language                  []string
	Location                  string
	// Envelope and Body describe the message inside a message/rfc822 part.
	Envelope *Envelope
	Body     *BodyStructure
	// Parts are the parts of a multipart.
	Parts []*BodyStructure
	// Extensions holds values beyond the fields known here.
	Extensions []Value
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// maxSection bounds the length of a section number, which would otherwise grow
// with the square of the depth.
const maxSection = 1000

// parseStructure reads a body structure. It reports false when some part does
// not have the required shape.
func parseStructure(v Value) (*BodyStructure, bool) {
	if v.Kind != KindList || len(v.List) == 0 {
		return nil, false
	}
	type job struct {
		v       Value
		node    *BodyStructure
		prefix  string // the section of the enclosing message or multipart
		message bool   // the body of a message, whose single part is prefix.1
	}
	root := &BodyStructure{}
	stack := []job{{v: v, node: root, message: true}}
	ok := true
	join := func(prefix string, n int) string {
		if len(prefix) > maxSection {
			return ""
		}
		if prefix == "" {
			return strconv.Itoa(n)
		}
		return prefix + "." + strconv.Itoa(n)
	}
	for len(stack) > 0 {
		j := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		f, b := j.v.List, j.node
		b.Lines = -1
		if len(f) == 0 {
			ok = false
			continue
		}
		var rest []Value
		if f[0].Kind == KindList {
			b.Type, b.Section = "multipart", j.prefix
			n := 0
			for n < len(f) && f[n].Kind == KindList {
				part := &BodyStructure{}
				b.Parts = append(b.Parts, part)
				stack = append(stack, job{v: f[n], node: part, prefix: join(j.prefix, n+1)})
				n++
			}
			if n >= len(f) {
				ok = false
				continue
			}
			b.Subtype = lower(f[n].Text())
			rest = f[n+1:]
			if len(rest) > 0 {
				b.Params, rest = parseParams(rest[0]), rest[1:]
			}
		} else {
			if j.message {
				b.Section = join(j.prefix, 1)
			} else {
				b.Section = j.prefix
			}
			if len(f) < 7 {
				ok = false
			}
			get := func(i int) Value {
				if i < len(f) {
					return f[i]
				}
				return Value{}
			}
			b.Type, b.Subtype = lower(get(0).Text()), lower(get(1).Text())
			b.Params = parseParams(get(2))
			b.ID, b.Description, b.Encoding = get(3).Text(), get(4).Text(), get(5).Text()
			if n, good := get(6).Number(); good {
				b.Size = int64(n & (1<<63 - 1))
			} else {
				ok = false
			}
			next := 7
			switch {
			case b.Type == "text":
				if n, good := get(7).Number(); good {
					b.Lines = int64(n & (1<<63 - 1))
				}
				next = 8
			case b.Type == "message" && (b.Subtype == "rfc822" || b.Subtype == "global") && get(8).Kind == KindList:
				b.Envelope = parseEnvelope(get(7))
				b.Body = &BodyStructure{}
				// The parts of an embedded multipart are numbered under this
				// part; a single-part body is its part 1.
				stack = append(stack, job{v: get(8), node: b.Body, prefix: b.Section, message: true})
				if n, good := get(9).Number(); good {
					b.Lines = int64(n & (1<<63 - 1))
				}
				next = 10
			}
			if next < len(f) {
				b.MD5, rest = f[next].Text(), f[next+1:]
			}
		}
		if len(rest) > 0 {
			if d := rest[0].List; len(d) > 0 {
				b.Disposition = &Disposition{Type: lower(d[0].Text())}
				if len(d) > 1 {
					b.Disposition.Params = parseParams(d[1])
				}
			}
			rest = rest[1:]
		}
		if len(rest) > 0 {
			if rest[0].Kind == KindList {
				b.Language = atoms(rest[0].List)
			} else if !rest[0].IsNil() {
				b.Language = []string{rest[0].Text()}
			}
			rest = rest[1:]
		}
		if len(rest) > 0 {
			b.Location, rest = rest[0].Text(), rest[1:]
		}
		if len(rest) > 0 {
			b.Extensions = rest
		}
	}
	return root, ok
}

func parseParams(v Value) []Parameter {
	var out []Parameter
	for i := 0; i+1 < len(v.List); i += 2 {
		out = append(out, Parameter{lower(v.List[i].Text()), v.List[i+1].Text()})
	}
	return out
}
