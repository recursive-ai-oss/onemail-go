package imap

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onemail/item"
)

// Criteria is what a message must match in Search, Sort and Thread. Build one
// with the functions of this package and combine them with And, Or and Not.
// Strings are sent quoted or as literals, never as they are.
type Criteria struct {
	key      string
	text     []string // string arguments
	number   *uint64
	date     time.Time
	set      SeqSet
	children []Criteria
}

func key(k string) Criteria { return Criteria{key: k} }

// All matches every message.
func All() Criteria { return key("ALL") }

// Answered matches \Answered.
func Answered() Criteria { return key("ANSWERED") }

// Deleted matches \Deleted.
func Deleted() Criteria { return key("DELETED") }

// Draft matches \Draft.
func Draft() Criteria { return key("DRAFT") }

// Flagged matches \Flagged.
func Flagged() Criteria { return key("FLAGGED") }

// New matches messages that are recent and not seen (IMAP4rev1).
func New() Criteria { return key("NEW") }

// Seen matches \Seen.
func Seen() Criteria { return key("SEEN") }

// Unseen matches messages without \Seen.
func Unseen() Criteria { return key("UNSEEN") }

func textKey(k string, text ...string) Criteria { return Criteria{key: k, text: text} }

// Bcc matches text in the Bcc field.
func Bcc(s string) Criteria { return textKey("BCC", s) }

// Body matches text in the body.
func Body(s string) Criteria { return textKey("BODY", s) }

// Cc matches text in the Cc field.
func Cc(s string) Criteria { return textKey("CC", s) }

// From matches text in the From field.
func From(s string) Criteria { return textKey("FROM", s) }

// Subject matches text in the Subject field.
func Subject(s string) Criteria { return textKey("SUBJECT", s) }

// Text matches text in the header or body.
func Text(s string) Criteria { return textKey("TEXT", s) }

// To matches text in the To field.
func To(s string) Criteria { return textKey("TO", s) }

// Header matches text in the named field; "" matches any message that has it.
func Header(field, s string) Criteria { return textKey("HEADER", field, s) }

// Keyword matches messages with the flag.
func Keyword(flag string) Criteria { return textKey("KEYWORD", flag) }

// Unkeyword matches messages without the flag.
func Unkeyword(flag string) Criteria { return textKey("UNKEYWORD", flag) }

func numberKey(k string, n uint64) Criteria { return Criteria{key: k, number: &n} }

// Larger matches messages of more than n bytes.
func Larger(n uint64) Criteria { return numberKey("LARGER", n) }

// Smaller matches messages of fewer than n bytes.
func Smaller(n uint64) Criteria { return numberKey("SMALLER", n) }

// ModSeq matches messages changed at or after n; it needs CONDSTORE.
func ModSeq(n uint64) Criteria { return numberKey("MODSEQ", n) }

func dateKey(k string, t time.Time) Criteria { return Criteria{key: k, date: t} }

// Before matches messages received before the date of t.
func Before(t time.Time) Criteria { return dateKey("BEFORE", t) }

// On matches messages received on the date of t.
func On(t time.Time) Criteria { return dateKey("ON", t) }

// Since matches messages received on or after the date of t.
func Since(t time.Time) Criteria { return dateKey("SINCE", t) }

// SentBefore matches by the Date field.
func SentBefore(t time.Time) Criteria { return dateKey("SENTBEFORE", t) }

// SentSince matches by the Date field.
func SentSince(t time.Time) Criteria { return dateKey("SENTSINCE", t) }

// InSet matches the messages of set, by unique identifier when set holds those.
func InSet(set SeqSet) Criteria { return Criteria{key: "SET", set: set} }

// And matches what all of the criteria match; with none, every message.
func And(c ...Criteria) Criteria { return Criteria{key: "AND", children: c} }

// Or matches what any of the criteria match.
func Or(c ...Criteria) Criteria { return Criteria{key: "OR", children: c} }

// Not matches what c does not.
func Not(c Criteria) Criteria { return Criteria{key: "NOT", children: []Criteria{c}} }

// maxCriteria bounds the depth of a tree of criteria.
const maxCriteria = 100

// ascii reports whether every string can be sent without a charset, and whether
// the tree asks for mod-sequences.
func (c Criteria) scan(depth int, ascii, modSeq *bool) {
	for _, s := range c.text {
		for i := 0; i < len(s); i++ {
			if s[i] >= 0x80 {
				*ascii = false
			}
		}
	}
	*modSeq = *modSeq || c.key == "MODSEQ"
	if depth < maxCriteria {
		for _, child := range c.children {
			child.scan(depth+1, ascii, modSeq)
		}
	}
}

func (c Criteria) append(cmd *Command, depth int) {
	if depth > maxCriteria {
		cmd.fail("criteria nested too deeply")
		return
	}
	switch c.key {
	case "AND":
		if len(c.children) == 0 {
			cmd.Atom("ALL")
			return
		}
		if depth > 0 {
			cmd.Open()
		}
		for _, child := range c.children {
			child.append(cmd, depth+1)
		}
		if depth > 0 {
			cmd.Close()
		}
	case "OR":
		if len(c.children) == 0 {
			cmd.fail("Or of nothing")
			return
		}
		// OR takes two keys, so a longer list nests to the right.
		for i, child := range c.children {
			if i < len(c.children)-1 {
				cmd.Atom("OR")
			}
			child.append(cmd, depth+1)
		}
	case "NOT":
		cmd.Atom("NOT")
		c.children[0].append(cmd, depth+1)
	case "SET":
		if c.set.IsUID() {
			cmd.Atom("UID")
		}
		cmd.Set(c.set)
	case "KEYWORD", "UNKEYWORD":
		if !isFlag(c.text[0]) || strings.HasPrefix(c.text[0], `\`) {
			cmd.fail("not a keyword")
			return
		}
		cmd.Atom(c.key).Atom(c.text[0])
	case "":
		cmd.fail("empty criteria")
	default:
		cmd.Atom(c.key)
		for i, s := range c.text {
			if c.key == "HEADER" && i == 0 {
				cmd.String(s)
			} else {
				cmd.Quoted(s)
			}
		}
		if c.number != nil {
			cmd.Number(*c.number)
		}
		if !c.date.IsZero() {
			cmd.Atom(c.date.Format("2-Jan-2006"))
		}
	}
}

type searchConfig struct {
	uid                    bool
	min, max, count, every bool
}

// SearchOption changes what Search, Sort and Thread return.
type SearchOption func(*searchConfig)

// ReturnUIDs gives unique identifiers instead of sequence numbers.
func ReturnUIDs() SearchOption { return func(c *searchConfig) { c.uid = true } }

// ReturnMin asks Search for the lowest match.
func ReturnMin() SearchOption { return func(c *searchConfig) { c.min = true } }

// ReturnMax asks Search for the highest match.
func ReturnMax() SearchOption { return func(c *searchConfig) { c.max = true } }

// ReturnCount asks Search for the number of matches.
func ReturnCount() SearchOption { return func(c *searchConfig) { c.count = true } }

// ReturnAll asks Search for the matches themselves, which it gives anyway when
// no other Return option is used.
func ReturnAll() SearchOption { return func(c *searchConfig) { c.every = true } }

// SearchResult is what a search found.
type SearchResult struct {
	// Numbers are the matches, at most Limits.MaxItems of them.
	Numbers []uint32
	// Min, Max and Count are set when asked for; Min and Max are 0 when
	// nothing matched.
	Min, Max, Count uint32
	// ModSeq is the highest mod-sequence of the matches of a ModSeq search.
	ModSeq uint64
	// UID says that the numbers are unique identifiers.
	UID bool
}

// Set returns the matches as a set for further commands.
func (r SearchResult) Set() SeqSet {
	s := SeqNums(r.Numbers...)
	s.uid = r.UID
	return s
}

func verbFor(name string, uid bool) *Command {
	if uid {
		name = "UID " + name
	}
	return NewCommand(name)
}

// appendCriteria writes the criteria, after a charset when the command takes
// one or the strings need it.
func (c *Client) appendCriteria(cmd *Command, criteria Criteria, charsetAlways bool) error {
	ascii, modSeq := true, false
	criteria.scan(0, &ascii, &modSeq)
	if modSeq {
		if err := c.need("CONDSTORE"); err != nil {
			return err
		}
	}
	if charsetAlways {
		cmd.Atom("UTF-8")
	} else if !ascii && !c.c.UTF8() {
		cmd.Atom("CHARSET").Atom("UTF-8")
	}
	criteria.append(cmd, 0)
	return cmd.Err()
}

// Search finds the messages of the selected mailbox that match. With Return
// options it uses ESEARCH (RFC 4731) when the server has it, and otherwise
// works them out from the matches.
func (c *Client) Search(ctx context.Context, criteria Criteria, opts ...SearchOption) (*SearchResult, error) {
	var s searchConfig
	for _, o := range opts {
		o(&s)
	}
	asked := s.min || s.max || s.count || s.every
	cmd := verbFor("SEARCH", s.uid)
	if asked && c.c.HasCapability("ESEARCH") {
		cmd.Atom("RETURN").Open()
		for _, o := range []struct {
			on   bool
			name string
		}{{s.min, "MIN"}, {s.max, "MAX"}, {s.count, "COUNT"}, {s.every, "ALL"}} {
			if o.on {
				cmd.Atom(o.name)
			}
		}
		cmd.Close()
	}
	if err := c.appendCriteria(cmd, criteria, false); err != nil {
		return nil, err
	}
	maxItems := c.c.cfg.limits.MaxItems
	res := &SearchResult{UID: s.uid, Numbers: []uint32{}}
	extended, tooMany := false, false
	take := func(numbers []uint32) {
		if len(numbers) > maxItems-len(res.Numbers) {
			tooMany = true
			return
		}
		res.Numbers = append(res.Numbers, numbers...)
	}
	tag := c.c.NextTag()
	cmd.SetTag(tag)
	_, err := c.run(ctx, cmd, func(r *Response) {
		if numbers, modSeq, ok := r.Search(); ok && r.Name == "SEARCH" {
			take(numbers)
			res.ModSeq = max(res.ModSeq, modSeq)
		}
		if e, ok := r.ESearch(); ok && (e.Tag == "" || e.Tag == tag) {
			extended = true
			for _, i := range e.Items {
				n, _ := i.Value.Number()
				n32 := uint32(min(n, math.MaxUint32))
				switch i.Name {
				case "MIN":
					res.Min = n32
				case "MAX":
					res.Max = n32
				case "COUNT":
					res.Count = n32
				case "MODSEQ":
					res.ModSeq = n
				case "ALL":
					if set, err := ParseSeqSet(i.Value.Text()); err == nil {
						// Held against what is left, so that a set that does not
						// fit is not expanded: a line may name four billion.
						if tooMany || set.Count(0) > uint64(maxItems-len(res.Numbers)) {
							tooMany = true
						} else {
							take(set.Numbers(0, -1))
						}
					}
				}
			}
		}
	})
	if err == nil && tooMany {
		err = &item.LimitError{Limit: "search results", Max: int64(maxItems)}
	}
	if err != nil {
		return nil, err
	}
	if !extended && len(res.Numbers) > 0 {
		if s.min {
			res.Min = slices.Min(res.Numbers)
		}
		if s.max {
			res.Max = slices.Max(res.Numbers)
		}
	}
	if !extended && s.count {
		res.Count = uint32(len(res.Numbers))
	}
	return res, nil
}

// SortKey is one key of a sort.
type SortKey struct {
	// Key is SortArrival and the like.
	Key     string
	Reverse bool
}

// The keys of RFC 5256.
const (
	SortArrival = "ARRIVAL"
	SortCc      = "CC"
	SortDate    = "DATE"
	SortFrom    = "FROM"
	SortSize    = "SIZE"
	SortSubject = "SUBJECT"
	SortTo      = "TO"
)

// Sort is Search with the server ordering the matches (RFC 5256). The result's
// order is the server's.
func (c *Client) Sort(ctx context.Context, keys []SortKey, criteria Criteria, opts ...SearchOption) ([]uint32, error) {
	var s searchConfig
	for _, o := range opts {
		o(&s)
	}
	if err := c.need("SORT"); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, argumentError("no sort key")
	}
	cmd := verbFor("SORT", s.uid).Open()
	for _, k := range keys {
		if k.Reverse {
			cmd.Atom("REVERSE")
		}
		if !isAtom(k.Key) {
			return nil, argumentError("not a sort key")
		}
		cmd.Atom(upper(k.Key))
	}
	cmd.Close()
	if err := c.appendCriteria(cmd, criteria, true); err != nil {
		return nil, err
	}
	out := []uint32{}
	tooMany := false
	_, err := c.run(ctx, cmd, func(r *Response) {
		if numbers, _, ok := r.Search(); ok && r.Name == "SORT" {
			if len(numbers) > c.c.cfg.limits.MaxItems-len(out) {
				tooMany = true
				return
			}
			out = append(out, numbers...)
		}
	})
	if err == nil && tooMany {
		err = &item.LimitError{Limit: "sort results", Max: int64(c.c.cfg.limits.MaxItems)}
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// The threading algorithms of RFC 5256.
const (
	ThreadReferences     = "REFERENCES"
	ThreadOrderedSubject = "ORDEREDSUBJECT"
)

// ThreadNode is a message in a thread and its replies.
type ThreadNode struct {
	// Number is 0 for a parent the server has no message for.
	Number   uint32
	Children []*ThreadNode
}

// Thread groups the matches into conversations (RFC 5256).
func (c *Client) Thread(ctx context.Context, algorithm string, criteria Criteria, opts ...SearchOption) ([]*ThreadNode, error) {
	var s searchConfig
	for _, o := range opts {
		o(&s)
	}
	if !isAtom(algorithm) {
		return nil, argumentError("not a threading algorithm")
	}
	if err := c.need("THREAD=" + upper(algorithm)); err != nil {
		return nil, err
	}
	cmd := verbFor("THREAD", s.uid).Atom(upper(algorithm))
	if err := c.appendCriteria(cmd, criteria, true); err != nil {
		return nil, err
	}
	out := []*ThreadNode{}
	kept := c.c.budget()
	_, err := c.run(ctx, cmd, func(r *Response) {
		if r.data("THREAD") && kept.take(r) {
			out = append(out, threads(r.Data)...)
		}
	})
	if err == nil {
		err = kept.err()
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// threads reads the thread lists of a THREAD response: the numbers of a list
// are a chain of replies, and the lists after them are branches of the last.
// It keeps its own stack, so depth costs no recursion.
func threads(lists []Value) []*ThreadNode {
	type job struct {
		list   []Value
		parent *ThreadNode
	}
	root := &ThreadNode{}
	var stack []job
	push := func(lists []Value, parent *ThreadNode) {
		for i := len(lists) - 1; i >= 0; i-- {
			if lists[i].Kind == KindList {
				stack = append(stack, job{lists[i].List, parent})
			}
		}
	}
	push(lists, root)
	for len(stack) > 0 {
		j := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		at, i := j.parent, 0
		for ; i < len(j.list); i++ {
			n, ok := number32(j.list[i])
			if !ok {
				break
			}
			node := &ThreadNode{Number: n}
			at.Children = append(at.Children, node)
			at = node
		}
		if i == 0 && len(j.list) > 0 {
			node := &ThreadNode{}
			at.Children = append(at.Children, node)
			at = node
		}
		push(j.list[i:], at)
	}
	return root.Children
}
