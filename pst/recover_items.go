package pst

// Folders and items of a recovery, read by the usual messaging layer over the
// verified blocks of one object at a time.

import (
	"crypto/sha256"
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

type (
	tableContext = *ltp.TableContext
	tableRow     = ltp.Row
)

// holes watches the properties of an item being recovered.
type holes struct {
	r    *Recovery
	have map[ndb.BID]bool
	list []MissingValue
	// trees remembers what complete found, as many values may share one tree.
	trees map[ndb.BID]bool
	// heap reports a value of the heap itself that could not be read, as
	// against one kept in a subnode.
	heap bool
	err  error
}

func (h *holes) missing(sub ndb.NID, id uint16, t mapi.PropType, partial bool) {
	h.list = append(h.list, MissingValue{Subnode: sub, ID: mapi.ID(id), Type: t, Partial: partial})
}

// complete reports whether every block of a data tree is there.
func (h *holes) complete(data ndb.BID) (whole bool) {
	if whole, ok := h.trees[data]; ok {
		return whole
	}
	defer func() {
		if h.trees == nil {
			h.trees = map[ndb.BID]bool{}
		}
		h.trees[data] = whole
	}()
	queue := []ndb.BID{data}
	met := map[ndb.BID]bool{0: true}
	for i := 0; i < len(queue); i++ {
		id := key(queue[i])
		if met[id] {
			continue
		}
		met[id] = true
		if !h.have[id] {
			return false
		}
		if !id.IsInternal() {
			continue
		}
		b, _, err := h.r.block(id)
		if err != nil {
			h.err = err
			return false
		}
		same, _, ok, err := h.r.children(b)
		if err != nil || !ok {
			h.err = err
			return false
		}
		queue = append(queue, same...)
	}
	return true
}

// incompleteContent is what could be read of a value that has holes.
type incompleteContent struct{ item.Content }

func (incompleteContent) Incomplete() bool { return true }

// Incomplete reports that a property of a recovered item holds only the pieces
// that could be read of its value.
func Incomplete(p mapi.Property) bool {
	for i := range p.Count() {
		if _, ok := p.Value(i).(incompleteContent); ok {
			return true
		}
	}
	return false
}

// subnodeValue makes the property of a value kept in a subnode while an item
// is recovered. Only such values can be cut: the rest lie in the heap.
func (r *reading) subnodeValue(id uint16, t mapi.PropType, v ltp.Value) (p mapi.Property, ok bool, err error) {
	h := r.s.holes
	drop := func() (mapi.Property, bool, error) {
		h.missing(r.sub, id, t, false)
		r.report(DefectValueUnreadable)
		return mapi.Property{}, false, nil
	}
	e, ok, err := r.h.Subnode(ndb.NID(v.HNID()))
	if err != nil {
		return p, false, err
	}
	if !ok {
		return drop()
	}
	// A tree may also state more than its blocks hold.
	whole := h.complete(e.Data) && !v.Incomplete()
	if h.err != nil {
		return p, false, h.err
	}
	// Of a value with a block gone, the other blocks are what there is.
	var left *ndb.Data
	if !whole {
		if left, err = r.s.f.Data(e.Data); err != nil {
			return p, false, err
		}
	}
	var sized interface{ Size() (int64, error) } = v
	if left != nil {
		sized = left
	}
	if fits, err := r.loads(sized); !fits || err != nil {
		if err != nil {
			return p, false, err
		}
		return drop()
	}
	if whole {
		rc, err := v.Open()
		if err != nil {
			if errorIsUnreadable(err) {
				return drop()
			}
			return p, false, err
		}
		rc.Close()
	}
	size, err := sized.Size()
	if err != nil {
		return p, false, err
	}
	if size > r.s.limits.Structure.MaxValueBytes && r.s.limits.Structure.MaxValueBytes >= 0 {
		return drop()
	}
	if whole {
		return r.storedProperty(id, t, v)
	}
	// The values of a multi-valued property are cut out of the whole, so a
	// hole leaves none that can be told apart.
	if t.Multi() || size == 0 {
		return drop()
	}
	h.missing(r.sub, id, t, true)
	r.report(DefectValueUnreadable)
	p = mapi.NewLazyProperty(mapi.ID(id), t, incompleteContent{left})
	r.name(&p)
	return p, true, nil
}

// folders reads the folder tree. Where the tree or the hierarchy tables are
// damaged, folder nodes the hierarchy does not reach are placed by the parent
// their node names.
func (r *Recovery) folders() error {
	var nodes []ndb.Node
	var blocks []ndb.Block
	var ids []ndb.NID
	for id := range r.current {
		switch t := id.Type(); {
		case id == ndb.NIDMessageStore, id == ndb.NIDNameToIDMap, t == ndb.NIDTypeNormalFolder,
			t == ndb.NIDTypeSearchFolder, t == ndb.NIDTypeHierarchyTable:
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	met := map[ndb.BID]bool{0: true}
	for _, id := range ids {
		n := r.current[id]
		nodes = append(nodes, n)
		c, err := r.closureOf(met, n.Data, n.Sub, -1, -1)
		if err != nil {
			return err
		}
		blocks = append(blocks, c.blocks...)
	}
	s, err := newStore(r.file(nodes, blocks), r.limits)
	if err != nil {
		return err
	}
	r.store = s
	r.hierarchyClean = r.nodesClean && len(s.log.list) == 0 && len(s.f.Defects()) == 0
	if r.hierarchyClean {
		return nil
	}

	// One view over every folder node, for those the hierarchy does not reach.
	view := r.view(nodes, blocks)
	var lost []*Folder
	for _, id := range ids {
		t := id.Type()
		if s.byID[id] != nil || t != ndb.NIDTypeNormalFolder && t != ndb.NIDTypeSearchFolder || len(lost) >= r.limits.MaxFolders {
			continue
		}
		f := &Folder{ID: id, store: s, Search: t == ndb.NIDTypeSearchFolder}
		rd, err := view.node(id)
		if err != nil {
			return err
		}
		if rd != nil && rd.charge(&s.folderBudget) {
			pc, err := rd.context()
			if err != nil {
				return err
			}
			if pc != nil {
				props, err := rd.properties(pc)
				if err != nil {
					return err
				}
				f.props.Props = mapi.NewBag(props...)
				f.Name, _ = f.props.String(mapi.PidTagDisplayName)
				f.Name = s.cutName(f.Name, f.ID)
			}
		}
		lost = append(lost, f)
	}
	pending := map[ndb.NID]*Folder{}
	for _, f := range lost {
		pending[f.ID] = f
	}
	root := s.byID[ndb.NIDRootFolder]
	if root == nil {
		if root = pending[ndb.NIDRootFolder]; root != nil {
			delete(pending, root.ID)
		} else {
			root = &Folder{ID: ndb.NIDRootFolder, store: s}
		}
		s.byID[root.ID] = root
		s.folders = append(s.folders, root)
	}
	for _, f := range lost {
		// The chain of unplaced folders above f, up to a placed one or a loop.
		var chain []*Folder
		above := root
		for at := f; at != nil && pending[at.ID] != nil; {
			delete(pending, at.ID)
			chain = append(chain, at)
			parent := r.current[at.ID].Parent
			if p := s.byID[parent]; p != nil {
				above = p
				break
			}
			at = pending[parent]
		}
		for _, at := range slices.Backward(chain) {
			if above.Depth >= r.limits.MaxFolderDepth {
				above = root
			}
			at.parent, at.Depth = above, above.Depth+1
			above.children = append(above.children, at)
			s.byID[at.ID] = at
			s.folders = append(s.folders, at)
			above = at
		}
	}
	return nil
}

// shortRanges is how many byte ranges an item lists once those of a listing
// are used up.
const shortRanges = 16

// origin is how an item was found.
type origin struct {
	status item.RecoveryStatus
	node   bool // a node names it
	place  bool
	reason string
	codes  []item.Code
}

// read reads the item of one version of a node. It returns nil when nothing of
// a message can be read there.
func (r *Recovery) read(n ndb.Node, o origin) (*Recovered, error) {
	v := version{n.NID, key(n.Data)}
	c, err := r.closure(n.Data, n.Sub, r.cfg.maxBlocks, max(r.visits, 0))
	if err != nil {
		return nil, err
	}
	if c.over && r.visits <= int64(len(c.blocks)) {
		// Items after this one are not read for the same reason.
		r.report(DefectLimitReached, -1)
	}
	r.visits -= int64(len(c.blocks))
	view := r.view(nil, c.blocks)
	view.holes = &holes{r: r, have: c.have}
	// Each version of a node is an item of its own, and is counted as one.
	view.walk = r.walk
	r.walk.forget(n.NID)
	// The message's provenance points here; it is filled in once the item has
	// been read and what is missing of it is known.
	rec := &item.Recovery{}
	view.recovery = rec
	folder := view.byID[n.Parent]
	if !o.node {
		folder = nil
	}
	m, err := view.message(n, folder, -1, nil)
	if err != nil {
		return nil, err
	}
	if m != nil {
		if err := load(m.Message); err != nil {
			return nil, err
		}
	}
	// A node with no name for a message that shows no class is no item.
	if m == nil || !o.node && m.Class() == "" {
		if o.node && !r.seen[v] {
			r.seen[v] = true
			r.unreadable = append(r.unreadable, Unreadable{NID: n.NID, BID: n.Data, Ranges: c.ranges, Lost: c.lost})
			r.report(DefectMessageUnreadable, -1)
		}
		return nil, nil
	}
	codes := slices.Clone(o.codes)
	if n := int64(len(c.ranges) + len(c.lost)); n > r.rangesLeft {
		c.ranges = slices.Clone(c.ranges[:min(len(c.ranges), shortRanges)])
		c.lost = slices.Clone(c.lost[:min(len(c.lost), shortRanges)])
		codes = append(codes, DefectLimitReached)
		r.report(DefectLimitReached, -1)
	} else {
		r.rangesLeft -= n
	}
	if c.damaged {
		codes = append(codes, DefectBlockDamaged)
	}
	if c.absent {
		codes = append(codes, DefectBlockMissing)
	}
	damaged := !c.whole()
	list, _ := view.log.report()
	// Something of this item is past a limit, and raising it gets that back.
	if slices.ContainsFunc(list, func(d item.Defect) bool { return d.Code == DefectLimitReached }) {
		codes, damaged = append(codes, DefectLimitReached), true
		r.report(DefectLimitReached, -1)
	}
	if o.node {
		if !ambiguousOnly(list, view.f.Defects(), m.Defects()) {
			codes, damaged = append(codes, DefectMessageDamaged), true
		}
	} else {
		damaged = damaged || view.holes.heap
	}
	*rec = item.Recovery{Status: o.status, Reason: o.reason, Ranges: c.ranges, Lost: c.lost}
	if damaged && o.status != item.RecoveredFreeSpace {
		rec.Status, rec.Reason = item.RecoveredPartial, o.reason+"; part of it is missing"
	}
	rec.Defects = recoveryDefects(codes)
	return &Recovered{Recovery: rec, NID: n.NID, BID: n.Data, Missing: view.holes.list,
		PlaceInFolder: o.place && folder != nil, Message: m}, nil
}

// load reads every part of a message, so that what is wrong with it is known.
func load(m *mapi.Message) error {
	queue := []*mapi.Message{m}
	for len(queue) > 0 {
		m, queue = queue[len(queue)-1], queue[:len(queue)-1]
		if _, err := m.RecipientTable(); err != nil {
			return err
		}
		list, err := m.AttachmentTable()
		if err != nil {
			return err
		}
		for _, a := range list {
			inner, err := a.Message()
			if err != nil {
				return err
			}
			if inner != nil {
				queue = append(queue, inner)
			}
		}
	}
	return nil
}

// unnamed finds messages no node names: data blocks that hold a property
// context with a message class and that no version of a node accounts for.
func (r *Recovery) unnamed(emit func(*Recovered) bool) error {
	accounted := map[ndb.BID]bool{0: true}
	var queue []ndb.BID
	live := map[[sha256.Size]byte]bool{}
	for id, n := range r.current {
		queue = append(queue, n.Data, n.Sub)
		if _, ok := r.live[id]; !ok || !isMessage(id) {
			continue
		}
		b, ok, err := r.block(n.Data)
		if err != nil {
			return err
		}
		if ok && !n.Data.IsInternal() {
			data, err := r.reader.ReadBlock(b)
			if err != nil {
				return err
			}
			live[sha256.Sum256(data)] = true
		}
	}
	for _, list := range r.older {
		for _, n := range list {
			queue = append(queue, n.Data, n.Sub)
		}
	}
	for len(queue) > 0 {
		id := key(queue[len(queue)-1])
		queue = queue[:len(queue)-1]
		if accounted[id] {
			continue
		}
		accounted[id] = true
		if !id.IsInternal() {
			continue
		}
		b, ok, err := r.block(id)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		same, roots, _, err := r.children(b)
		if err != nil {
			return err
		}
		queue = append(append(queue, same...), roots...)
	}
	var rest []ndb.BID
	for id := range r.blocks {
		if !id.IsInternal() && !accounted[id] {
			rest = append(rest, id)
		}
	}
	slices.Sort(rest)
	for _, id := range rest {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		o := origin{status: item.RecoveredOrphaned, codes: []item.Code{DefectSubnodesNotFound},
			reason: "a message block no node names"}
		if r.bClean && !r.blocks[id].inTree {
			o.status, o.reason = item.RecoveredFreeSpace, "a message block in freed space"
		}
		if !r.cfg.forensic && o.status == item.RecoveredFreeSpace {
			continue
		}
		b, ok, err := r.block(id)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		data, err := r.reader.ReadBlock(b)
		if err != nil {
			return err
		}
		// A heap whose client is a property context.
		if len(data) < 12 || data[2] != 0xec || data[3] != 0xbc || live[sha256.Sum256(data)] {
			continue
		}
		it, err := r.read(ndb.Node{Data: id}, o)
		if err != nil {
			return err
		}
		if it != nil && !emit(it) {
			return errStop
		}
	}
	return nil
}
