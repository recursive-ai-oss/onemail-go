package mapi

import (
	"errors"
	"slices"

	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of the property model and of the readers that
// fill it.
const Family item.Family = "mapi"

// The defects of the model.
const (
	// DefectAmbiguousDuplicateProperty: a property is stored twice; the last
	// one counts.
	DefectAmbiguousDuplicateProperty item.Code = "ambiguous-duplicate-property"
	// DefectAmbiguousCodePage: there are 8-bit strings and no
	// PidTagMessageCodepage to say what they are in.
	DefectAmbiguousCodePage item.Code = "ambiguous-code-page"
	// DefectUnsupportedCodePage: the code page has no table, so 1252 is used.
	DefectUnsupportedCodePage item.Code = "unsupported-code-page"
	// DefectLowerLayerDefect: a recipient table, attachment table or embedded
	// message could not be read.
	DefectLowerLayerDefect item.Code = "lower-layer-defect"
	// DefectRecipientsIncomplete: not every recipient could be read, because
	// the recipient table was cut, damaged or over a limit. Readers record it
	// under their own family; [Message.RecipientsIncomplete] tells it of one
	// message. Writers and conversions report it as a loss.
	DefectRecipientsIncomplete item.Code = "recipients-incomplete"
	// DefectEmbeddingTooDeep: messages are nested beyond what is examined.
	DefectEmbeddingTooDeep item.Code = "embedding-too-deep"
)

var errNoMessage = errors.New("mapi: no embedded message")

const (
	defaultMaxDefects = 10_000
	// Defects stops at these, so that stores whose messages lead back to
	// themselves end.
	maxDefectDepth    = 64
	maxDefectMessages = 10_000
)

// Defects returns what was found wrong with the message, its recipients, its
// attachments and the messages embedded in them. It reads all of those.
func (m *Message) Defects() []item.Defect {
	var out []item.Defect
	add := func(code item.Code) {
		out = append(out, item.Defect{Family: Family, Code: code, Offset: -1})
	}
	type entry struct {
		m     *Message
		depth int
	}
	stack := []entry{{m, 0}}
	seen := 0
	for len(stack) > 0 && (m.maxDefects < 0 || len(out) <= m.maxDefects) {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen++; seen > maxDefectMessages {
			add(DefectEmbeddingTooDeep)
			break
		}
		recipients, err := e.m.RecipientTable()
		if err != nil {
			add(DefectLowerLayerDefect)
		}
		attachments, attachmentsErr := e.m.AttachmentTable()
		// Reading a table can add defects to the message, so its own come
		// after both.
		out = e.m.Object.defects(out)
		for _, r := range recipients {
			out = r.Object.defects(out)
		}
		if attachmentsErr != nil {
			add(DefectLowerLayerDefect)
		}
		var inner []entry
		for _, a := range attachments {
			out = a.Object.defects(out)
			if !a.HasMessage() {
				continue
			}
			if e.depth >= maxDefectDepth {
				add(DefectEmbeddingTooDeep)
				continue
			}
			child, err := a.Message()
			if err != nil {
				add(DefectLowerLayerDefect)
			}
			if child != nil {
				inner = append(inner, entry{child, e.depth + 1})
			}
		}
		slices.Reverse(inner)
		stack = append(stack, inner...)
	}
	if n := m.maxDefects; n >= 0 && len(out) > n {
		out = append(out[:n], item.Defect{Family: Family, Code: item.DefectLimitExceeded, Offset: -1})
	}
	return out
}

// defects appends what one object's container recorded and what its bag shows.
func (o *Object) defects(out []item.Defect) []item.Defect {
	out = append(out, o.found...)
	add := func(code item.Code) {
		out = append(out, item.Defect{Family: Family, Code: code, Offset: -1})
	}
	type identity struct {
		tag  Tag
		name PropertyName
	}
	seen := make(map[identity]bool, o.Props.Len())
	duplicate, narrow := false, false
	for p := range o.Props.All() {
		id := identity{tag: p.Tag}
		if p.Name != nil {
			id.name = *p.Name
		}
		if seen[id] && !duplicate {
			duplicate = true
			add(DefectAmbiguousDuplicateProperty)
		}
		seen[id] = true
		narrow = narrow || p.Type().Element() == TypeString8 && !asciiValues(p)
	}
	if narrow {
		n, source := o.statedCodePage()
		if source != CodePageMessage && source != CodePageDeclared && source != CodePageEnclosing {
			add(DefectAmbiguousCodePage)
		}
		if _, ok := lookupCodePage(n); !ok {
			add(DefectUnsupportedCodePage)
		}
	}
	return out
}

// asciiValues reports that every value of a property read into memory is ASCII,
// which reads the same in any code page a store states.
func asciiValues(p Property) bool {
	for i := range p.Count() {
		b, ok := p.memory(i)
		if !ok || slices.ContainsFunc(b, func(c byte) bool { return c >= 0x80 }) {
			return false
		}
	}
	return true
}
