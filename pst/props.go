package pst

import (
	"encoding/binary"
	"errors"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

var le = binary.LittleEndian

// What a property and a value of a multi-valued one take beside their bytes,
// and the most a heap keeps of its blocks.
const (
	propertyCost = 128
	valueCost    = 48
	maxHeapCost  = 16 << 16
)

// budget is the memory left for properties that are kept.
type budget struct{ left int64 }

// take spends n bytes, or nothing when there are not that many left.
func (b *budget) take(n int64) bool {
	if b == nil {
		return true
	}
	if n > b.left {
		return false
	}
	b.left -= n
	return true
}

// reading reads the properties of one object from the heap that holds them.
type reading struct {
	s *Store
	h *ltp.Heap
	// node and sub place the object, for defects.
	node, sub ndb.NID
	budget    *budget
	// tree counts what the message being read loads; nil outside messages.
	tree *tree
	// part is the message the object belongs to; nil outside messages.
	part *part
	// faults counts what was reported: something not read, or read in part.
	faults int
}

// keep charges the budget for something that will be kept, reporting when it
// is spent.
func (r *reading) keep(n int64) bool {
	if r.budget.take(n) {
		return true
	}
	r.report(DefectLimitReached)
	return false
}

func (r *reading) report(c item.Code) {
	r.faults++
	r.s.log.add(defect(c), r.node, r.sub)
	if r.part != nil {
		r.part.say(c)
	}
}

// done takes over what the heap found wrong.
func (r *reading) done() {
	list := r.h.Defects()
	for _, d := range list {
		r.s.log.add(d, r.node, r.sub)
	}
	if len(list) > 0 {
		r.report(DefectLowerLayerDefect)
	}
}

// open reads the heap of a node or subnode.
func (s *Store) open(data, sub ndb.BID, node, subnode ndb.NID) (*reading, error) {
	h, err := ltp.OpenHeap(s.f, data, sub, ltp.WithLimits(s.limits.Structure))
	if err != nil {
		return nil, err
	}
	return &reading{s: s, h: h, node: node, sub: subnode}, nil
}

// charge spends the budget a heap takes while what is read from it is kept. It
// is false when the budget is spent.
func (r *reading) charge(b *budget) bool {
	r.budget = b
	return r.keep(min(r.h.Len(), maxHeapCost))
}

// load counts the heap, and then the values read from it, against what the
// message of t may load. It is false when the heap does not fit.
func (r *reading) load(t *tree) bool {
	r.tree = t
	if r.charge(&t.budget) && t.load(r.h.Len(), 0) {
		return true
	}
	r.report(DefectLimitReached)
	return false
}

// loads counts a value held outside the heap. It is false, with a defect, when
// it does not fit; the value is then left out.
func (r *reading) loads(v interface{ Size() (int64, error) }) (bool, error) {
	if r.tree == nil {
		return true, nil
	}
	// Listing a value's blocks costs too, so none is listed once the
	// store has nothing left.
	if spent, _ := r.tree.walk.spentFor(r.tree.node); spent {
		r.report(DefectLimitReached)
		return false, nil
	}
	size, err := v.Size()
	if err != nil {
		return false, err
	}
	if !r.tree.load(size, 0) {
		r.report(DefectLimitReached)
		return false, nil
	}
	return true, nil
}

// context opens the property context. It returns nil, with a defect, when
// there is none.
func (r *reading) context() (*ltp.PropertyContext, error) {
	pc, err := r.h.PropertyContext()
	if err == nil && pc == nil {
		r.report(DefectContextUnreadable)
		r.done()
	}
	return pc, err
}

// table opens the table context. It returns nil, with a defect, when there is
// none.
func (r *reading) table() (*ltp.TableContext, error) {
	tc, err := r.h.TableContext()
	if err == nil && tc == nil {
		r.report(DefectContextUnreadable)
		r.done()
	}
	return tc, err
}

// properties reads a property context in identifier order.
func (r *reading) properties(pc *ltp.PropertyContext) ([]mapi.Property, error) {
	var props []mapi.Property
	n := 0
	for p, err := range pc.Properties() {
		if err != nil {
			return nil, err
		}
		if n++; n > r.s.limits.MaxProperties {
			r.report(DefectLimitReached)
			break
		}
		out, ok, err := r.property(p.ID, p.Type, p.Value)
		if err != nil {
			return nil, err
		}
		if ok {
			if !r.keep(propertyCost) {
				break
			}
			props = append(props, out)
		}
	}
	return props, nil
}

// row reads the cells of a table row, the row identifier and version left out.
func (r *reading) row(tc *ltp.TableContext, row ltp.Row) ([]mapi.Property, error) {
	var props []mapi.Property
	for _, c := range tc.Columns() {
		if c.ID == ltp.ColumnRowID || c.ID == ltp.ColumnRowVersion {
			continue
		}
		v, ok := row.Cell(c)
		if !ok {
			continue
		}
		if len(props) >= r.s.limits.MaxProperties {
			r.report(DefectLimitReached)
			break
		}
		p, ok, err := r.property(c.ID, c.Type, v)
		if err != nil {
			return nil, err
		}
		if ok {
			if !r.keep(propertyCost) {
				break
			}
			props = append(props, p)
		}
	}
	return props, nil
}

// property makes a property of a stored value. ok is false, with a defect, for
// a value that cannot be read.
//
// A value in the heap or the record is shared with the heap as read; one in a
// subnode is read when asked for.
func (r *reading) property(id uint16, t mapi.PropType, v ltp.Value) (p mapi.Property, ok bool, err error) {
	var raw []byte
	switch v.Storage() {
	case ltp.Inline:
		if raw, err = v.Bytes(); err != nil {
			return p, false, err
		}
	case ltp.InHeap:
		raw, ok, err = r.h.Alloc(ltp.HID(v.HNID()))
		if err != nil {
			return p, false, err
		}
		if !ok || int64(len(raw)) > r.s.limits.Structure.MaxValueBytes {
			if h := r.s.holes; h != nil {
				h.heap = true
				h.missing(r.sub, id, t, false)
			}
			r.report(DefectValueUnreadable)
			return p, false, nil
		}
	case ltp.InSubnode:
		if t == mapi.TypeObject {
			// A bare subnode identifier where MS-PST section 2.3.3.5 has a
			// structure in the heap. The identifier is the value.
			raw = le.AppendUint32(nil, uint32(v.HNID()))
			break
		}
		if r.s.holes != nil {
			return r.subnodeValue(id, t, v)
		}
		if fits, err := r.loads(v); !fits || err != nil {
			return p, false, err
		}
		return r.storedProperty(id, t, v)
	}
	return r.made(id, t, raw)
}

func errorIsUnreadable(err error) bool { return errors.Is(err, ltp.ErrUnreadable) }

// storedProperty makes the property of a value kept in a subnode.
func (r *reading) storedProperty(id uint16, t mapi.PropType, v ltp.Value) (p mapi.Property, ok bool, err error) {
	rc, err := v.Open()
	if errorIsUnreadable(err) {
		r.report(DefectValueUnreadable)
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	rc.Close()
	if !t.Multi() {
		var c item.Content = v
		if r.tree != nil {
			c = r.tree.keep(c)
		}
		p = mapi.NewLazyProperty(mapi.ID(id), t, c)
		r.name(&p)
		return p, true, nil
	}
	// The values of a multi-valued property are cut out of the whole,
	// which is read for it.
	size, err := v.Size()
	if err != nil || !r.keep(size) {
		return p, false, err
	}
	raw, err := v.Bytes()
	if errors.Is(err, item.ErrLimit) || err == nil && raw == nil {
		r.report(DefectValueUnreadable)
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	return r.made(id, t, raw)
}

// made makes a property of the bytes of its value.
func (r *reading) made(id uint16, t mapi.PropType, raw []byte) (p mapi.Property, ok bool, err error) {
	if t.Multi() {
		n, ok := count(t, raw)
		if !ok {
			r.report(DefectValueUnreadable)
			return p, false, nil
		}
		if !r.keep(int64(n) * valueCost) {
			return p, false, nil
		}
		values, ok := split(t, raw)
		if !ok {
			r.report(DefectValueUnreadable)
			return p, false, nil
		}
		p = mapi.NewMultiProperty(mapi.ID(id), t, values...)
	} else {
		if raw == nil {
			raw = []byte{}
		}
		p = mapi.NewProperty(mapi.ID(id), t, raw)
	}
	r.name(&p)
	return p, true, nil
}

// name gives a property of the named range its name, when the map has it.
func (r *reading) name(p *mapi.Property) {
	// A store has no property flags.
	p.Flags = 0
	if n, ok := r.s.names[p.ID()]; ok {
		p.Name = &n
	}
}

// count returns the number of values of a multi-valued property. Fixed-size
// values are packed; others follow a count and the offset of each (MS-PST
// section 2.3.3.4).
func count(t mapi.PropType, b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, true
	}
	if n := t.FixedSize(); n > 0 {
		return len(b) / n, len(b)%n == 0
	}
	if len(b) < 4 || uint64(le.Uint32(b)) > uint64(len(b)-4)/4 {
		return 0, false
	}
	return int(le.Uint32(b)), true
}

// split cuts the stored bytes of a multi-valued property into its values.
func split(t mapi.PropType, b []byte) ([][]byte, bool) {
	n, ok := count(t, b)
	if !ok {
		return nil, false
	}
	out := make([][]byte, n)
	if size := t.FixedSize(); size > 0 {
		for i := range out {
			out[i] = b[i*size : (i+1)*size : (i+1)*size]
		}
		return out, true
	}
	for i := range out {
		start, end := uint64(le.Uint32(b[4+4*i:])), uint64(len(b))
		if i+1 < n {
			end = uint64(le.Uint32(b[8+4*i:]))
		}
		// Values follow the offsets and each other.
		if start < uint64(4+4*n) || start > end || end > uint64(len(b)) {
			return nil, false
		}
		out[i] = b[start:end:end]
	}
	return out, true
}
