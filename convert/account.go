package convert

import (
	"fmt"

	"recursiveai.org/go/onemail/internal/brief"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// keySet is a set of MAPI property keys.
type keySet map[mapi.Key]bool

func keys(k ...mapi.Key) keySet {
	s := make(keySet, len(k))
	for _, x := range k {
		s[x] = true
	}
	return s
}

func (s keySet) add(k ...mapi.Key) {
	for _, x := range k {
		s[x] = true
	}
}

// bookkeeping are properties that describe an item's place in its store.
var bookkeeping = keys(
	mapi.ID(0x003B), mapi.ID(0x0041), mapi.ID(0x0043), mapi.ID(0x0051), mapi.ID(0x0052), // search keys and entry IDs of the sender and receiver
	mapi.ID(0x0C19), mapi.ID(0x0C1D), // sender entry ID and search key
	mapi.ID(0x0E05), mapi.ID(0x0E07), mapi.ID(0x0E08), mapi.ID(0x0E09), mapi.ID(0x0E17), mapi.ID(0x0E1B), // parent, flags, size, status
	mapi.ID(0x0E20), mapi.ID(0x0E21), mapi.ID(0x0E1F), mapi.ID(0x0E23), mapi.ID(0x0E27), mapi.ID(0x0E28), mapi.ID(0x0E29),
	mapi.ID(0x0FF4), mapi.ID(0x0FF6), mapi.ID(0x0FF7), mapi.ID(0x0FF8), mapi.ID(0x0FF9), mapi.ID(0x0FFB), mapi.ID(0x0FFE), mapi.ID(0x0FFF),
	mapi.ID(0x1080), mapi.ID(0x1081), mapi.ID(0x1082), // icon and last verb
	mapi.ID(0x3000), mapi.ID(0x300B), mapi.ID(0x340D), mapi.ID(0x3900), mapi.ID(0x3905), // row ID, search key, display types
	mapi.ID(0x3FDE), mapi.ID(0x3FF1), mapi.ID(0x3FF8), mapi.ID(0x3FF9), mapi.ID(0x3FFA), mapi.ID(0x3FFB), mapi.ID(0x3FFD), // code pages, locale, creator
	mapi.ID(0x5902), mapi.ID(0x5909), mapi.ID(0x5FE5), mapi.ID(0x5FF7), mapi.ID(0x5FEB),
	mapi.ID(0x65E0), mapi.ID(0x65E1), mapi.ID(0x65E2), mapi.ID(0x65E3), mapi.ID(0x6619), mapi.ID(0x6709),
)

// lossName names a property as a report does.
func lossName(k mapi.Key, p *mapi.Property) string {
	if info, ok := mapi.LookupKey(k); ok {
		return info.Name
	}
	switch k := k.(type) {
	case mapi.PropertyName:
		if k.Name != "" {
			return fmt.Sprintf("{%s}/%q", k.Set, brief.Name(k.Name))
		}
		return fmt.Sprintf("{%s}/\"%d\"", k.Set, k.LID)
	case mapi.ID:
		if p != nil {
			return fmt.Sprintf("0x%08X", uint32(p.Tag))
		}
		return fmt.Sprintf("0x%04X", uint16(k))
	}
	return "unknown"
}

// sweep reports every property of an object that the conversion did not use:
// bookkeeping and derived values as internal, the rest as dropped with code.
func (r *reporter) sweep(o *mapi.Object, path string, used, derived keySet, code item.Code) {
	for p := range o.Props.All() {
		k := p.Key()
		if used[k] {
			continue
		}
		l := item.Loss{Family: item.FamilyMAPI, Name: lossName(k, &p), Path: path}
		switch {
		case derived[k]:
			l.Kind, l.Code, l.Reason = item.LossInternal, CodeDerivedProperty, "follows from other values"
		case bookkeeping[k]:
			l.Kind, l.Code, l.Reason = item.LossInternal, CodeStoreBookkeeping, "belongs to the store"
		default:
			l.Kind, l.Code, l.Reason = item.LossDropped, code, "has no form in the target"
		}
		r.Add(l)
	}
}

// recipients reports that not every recipient of m was read.
func (r *reporter) recipients(m *mapi.Message, path string) {
	if m.RecipientsIncomplete() {
		r.Add(item.Loss{Family: item.FamilyMAPI, Name: "recipients", Path: path, Kind: item.LossDropped,
			Code: mapi.DefectRecipientsIncomplete, Reason: "not every recipient was read"})
	}
}

// property reports something about one property.
func (r *reporter) property(k mapi.Key, path string, kind item.LossKind, code item.Code, reason string) {
	r.Add(item.Loss{Family: item.FamilyMAPI, Name: lossName(k, nil), Kind: kind, Code: code, Reason: reason, Path: path})
}
