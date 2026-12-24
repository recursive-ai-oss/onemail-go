package pst_test

// Random editing of stores with shared and damaged structures: whatever an
// edit does not address must read the same afterwards, and a stop at any write
// must leave the old state or the new one.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// choices is a random source that a byte string drives, so that the fuzzer
// steers what a session does. Past its end a seeded generator takes over.
type choices struct {
	left []byte
	rest *rand.PCG
}

func (c *choices) Uint64() uint64 {
	if len(c.left) >= 8 {
		v := binary.LittleEndian.Uint64(c.left)
		c.left = c.left[8:]
		return v
	}
	return c.rest.Uint64()
}

func rich(r *rand.Rand, tag string, depth int) *mapi.Message {
	sizes := []int{0, 10, 500, 3000, 4000, 9000, 30000}
	size := func() int { return sizes[r.IntN(len(sizes))] }
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Note"), mapi.String(mapi.PidTagSubject, tag),
		mapi.Binary(mapi.ID(0x1013), long(size(), byte(r.Uint32()))))
	for i := range r.IntN(3) {
		m.AddRecipient(mapi.NewRecipient(mapi.Int32(mapi.ID(0x0c15), 1), mapi.String(mapi.ID(0x3001), fmt.Sprint(tag, "-r", i))))
	}
	for i := range r.IntN(3) {
		a := mapi.NewAttachment(mapi.String(mapi.PidTagAttachLongFilename, fmt.Sprint(tag, i)))
		if depth == 0 && r.IntN(4) == 0 {
			a.Props.Set(mapi.Int32(mapi.PidTagAttachMethod, 5))
			a.SetMessage(rich(r, tag+"-in", 1))
		} else {
			a.Props.Set(mapi.Int32(mapi.PidTagAttachMethod, 1))
			a.Props.Set(mapi.Binary(mapi.PidTagAttachDataBinary, long(size()*3, byte(r.Uint32()))))
		}
		m.AddAttachment(a)
	}
	return m
}

func base(t testing.TB, r *rand.Rand) []byte {
	var out recorded
	b, err := pst.NewBuilder(&out)
	must(t, err)
	defer b.Close()
	mk := func(p *pst.FolderWriter, name string, n, assoc int) *pst.FolderWriter {
		f, err := p.CreateFolder(name, "")
		must(t, err)
		for i := range n {
			_, err := f.AddMessage(rich(r, fmt.Sprint(name, "-", i), 0))
			must(t, err)
		}
		for i := range assoc {
			_, err := f.AddAssociatedMessage(rich(r, fmt.Sprint(name, "-a", i), 1))
			must(t, err)
		}
		return f
	}
	mk(b.IPMSubtree(), "Inbox", 5, 2)
	ar := mk(b.IPMSubtree(), "Archive", 2, 0)
	old := mk(ar, "Old", 3, 1)
	mk(old, "Older", 1, 0)
	mk(b.IPMSubtree(), "Sent", 2, 0)
	_, err = b.Complete()
	must(t, err)
	return out.data
}

func isFolder(id ndb.NID) bool {
	return id.Type() == ndb.NIDTypeNormalFolder || id.Type() == ndb.NIDTypeSearchFolder
}
func isMessage(id ndb.NID) bool {
	return id.Type() == ndb.NIDTypeNormalMessage || id.Type() == ndb.NIDTypeAssocMessage
}
func isTable(id ndb.NID) bool {
	switch id.Type() {
	case ndb.NIDTypeHierarchyTable, ndb.NIDTypeContentsTable, ndb.NIDTypeAssocContentsTable:
		return id != ndb.NIDNameToIDMap
	}
	return false
}

// raw is the content of a node: its data and everything under its subnodes.
func raw(f *ndb.File, data, sub ndb.BID) string {
	h := sha256.New()
	type q struct {
		nid       ndb.NID
		data, sub ndb.BID
	}
	list := []q{{0, data, sub}}
	for i := 0; i < len(list) && i < 2000; i++ {
		x := list[i]
		fmt.Fprintf(h, "n%x:", x.nid)
		if x.data != 0 {
			d, err := f.Data(x.data)
			if err != nil {
				fmt.Fprint(h, "E", err)
			} else if rc, err := d.Open(); err != nil {
				fmt.Fprint(h, "E", err)
			} else {
				n, err := io.Copy(h, rc)
				fmt.Fprint(h, "|", n, err, d.Incomplete())
			}
		}
		if x.sub != 0 {
			under, err := f.Subnodes(x.sub)
			if err != nil {
				fmt.Fprint(h, "E", err)
			}
			for _, s := range under {
				list = append(list, q{s.NID, s.Data, s.Sub})
			}
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:8])
}

var derived = map[uint16]bool{0x3602: true, 0x3603: true, 0x360a: true, 0x3617: true, 0x0e08: true, 0x67f3: true}

type state struct {
	nodes   map[ndb.NID]string // raw content of all but tables
	parent  map[ndb.NID]ndb.NID
	rows    map[ndb.NID]map[uint32]string // table -> row -> cells
	props   map[ndb.NID]string            // folder properties that are not counts
	logical map[ndb.NID]string
	defects map[string]int
}

func props(f *ndb.File, id ndb.NID) string {
	h, err := ltp.OpenNode(f, id)
	if err != nil {
		return "E" + err.Error()
	}
	pc, err := h.PropertyContext()
	if err != nil || pc == nil {
		return "nopc"
	}
	var out []string
	for p, err := range pc.Properties() {
		if err != nil {
			return "E" + err.Error()
		}
		if derived[p.ID] {
			continue
		}
		b, err := p.Value.Bytes()
		out = append(out, fmt.Sprintf("%04x/%x=%x%v", p.ID, p.Type, sha256.Sum256(b), err))
	}
	return strings.Join(out, ";")
}

func tableRows(f *ndb.File, id ndb.NID) map[uint32]string {
	out := map[uint32]string{}
	h, err := ltp.OpenNode(f, id)
	if err != nil {
		return map[uint32]string{0: "E" + err.Error()}
	}
	tc, err := h.TableContext()
	if err != nil || tc == nil {
		return map[uint32]string{0: "notc"}
	}
	for i := range tc.Len() {
		row, ok, err := tc.Row(i)
		if err != nil || !ok {
			out[uint32(i)] += "E"
			continue
		}
		var cells []string
		for _, c := range tc.Columns() {
			if c.ID == ltp.ColumnRowID || derived[c.ID] {
				continue
			}
			if v, ok := row.Cell(c); ok {
				b, err := v.Bytes()
				cells = append(cells, fmt.Sprintf("%04x=%x%v", c.ID, b, err))
			}
		}
		sort.Strings(cells)
		out[row.ID()] += strings.Join(cells, ";") + "|"
	}
	return out
}

// With adjusted, the store's own summary properties are not compared.
func logicalObject(adjusted bool, o *mapi.Object, skip ...mapi.ID) string {
	var lines []string
	for p := range o.Props.All() {
		if adjusted && (p.ID() == 0x0c15 || p.ID() >= 0x0e02 && p.ID() <= 0x0e07 || p.ID() == 0x0e1b) || p.ID() == 0x0e08 || p.ID() == 0x3007 || p.ID() == 0x3008 || slices.Contains(skip, p.ID()) {
			continue
		}
		h := sha256.New()
		failed := ""
		for i := range p.Count() {
			v, err := p.BytesAt(i)
			if err != nil {
				failed = " " + err.Error()
			}
			fmt.Fprint(h, len(v), err)
			h.Write(v)
		}
		lines = append(lines, fmt.Sprintf("%04x %x %x", uint16(p.ID()), p.Type(), h.Sum(nil)[:6])+failed)
	}
	slices.Sort(lines)
	return "{" + strings.Join(lines, ";") + "}"
}

// logicalRest is a message's recipients and attachments.
func logicalRest(adjusted bool, m *mapi.Message) string {
	var b strings.Builder
	rc, err := m.RecipientTable()
	fmt.Fprint(&b, err)
	for _, x := range rc {
		b.WriteString(" to" + logicalObject(adjusted, &x.Object, 0x67f2, 0x67f3, 0x0ff9, 0x0ffe, 0x0ff6, 0x3000, 0x300b, 0x0fff, 0x5fff, 0x5ff6))
	}
	at, err := m.AttachmentTable()
	fmt.Fprint(&b, err)
	for _, x := range at {
		b.WriteString(" with" + logicalObject(adjusted, &x.Object, 0x67f2, 0x67f3, 0x0e20, 0x0e21, 0x370b, 0x3701))
		if p, ok := x.Props.Get(mapi.PidTagAttachDataBinary); ok && !x.HasMessage() {
			v, err := p.BytesAt(0)
			fmt.Fprintf(&b, "data %d %x %x %v", len(v), sha256.Sum256(v), v[:min(len(v), 24)], err)
		}
		if x.HasMessage() {
			in, err := x.Message()
			if err != nil {
				// Said, so that a message that is stale is not taken for one that
				// reads short without saying so.
				fmt.Fprint(&b, "msg ", err)
			} else if in != nil {
				b.WriteString("msg" + logicalObject(adjusted, &in.Object, 0x67f2) + logicalRest(adjusted, in))
			}
		}
	}
	return b.String()
}

func take(t testing.TB, data []byte) state {
	f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	s := state{map[ndb.NID]string{}, map[ndb.NID]ndb.NID{}, map[ndb.NID]map[uint32]string{}, map[ndb.NID]string{}, map[ndb.NID]string{}, map[string]int{}}
	for n, err := range f.Nodes(0) {
		must(t, err)
		switch {
		case isFolder(n.NID):
			s.parent[n.NID] = n.Parent
			s.props[n.NID] = props(f, n.NID)
		case isTable(n.NID):
			s.rows[n.NID] = tableRows(f, n.NID)
		default:
			s.nodes[n.NID] = raw(f, n.Data, n.Sub)
			if isMessage(n.NID) {
				s.parent[n.NID] = n.Parent
			}
		}
	}
	return s
}

// defectsOf are what an editor finds wrong on opening.
func defectsOf(t testing.TB, data []byte) (map[string]int, error) {
	d := &disk{recorded: recorded{data: bytes.Clone(data)}}
	db, err := ndb.NewEditor(d, int64(len(data)), ndb.AllowRisks(ndb.RiskDamage))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	out := map[string]int{}
	for _, x := range db.File().Defects() {
		out[string(x.Code)]++
	}
	return out, nil
}

// wholeState is a hash of everything, for the power cuts.
func wholeState(data []byte) string {
	f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "unopenable " + err.Error()
	}
	h := sha256.New()
	for n, err := range f.Nodes(0) {
		if err != nil {
			return "walk " + err.Error()
		}
		fmt.Fprint(h, n.NID, n.Parent, raw(f, n.Data, n.Sub), ";")
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:8])
}

func nodesOf(t testing.TB, data []byte, keep func(ndb.Node) bool) []ndb.Node {
	f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	var out []ndb.Node
	for n, err := range f.Nodes(0) {
		must(t, err)
		if keep(n) {
			out = append(out, n)
		}
	}
	return out
}

var storeKinds = []string{"honest", "shared-counted", "shared-uncounted", "overcounted", "shared-subtree", "shared-table", "orphans", "lost-block", "lost-subnode", "attach-shared", "attach-uncounted", "hierarchy-twice", "shared-counted-many", "search-twin", "leaf-shared", "leaf-repeated", "folder-shared"}

// inject damages or shares something. It returns the new bytes and a name.
func inject(t *testing.T, data []byte, kind int, r *rand.Rand) ([]byte, string) {
	msgs := nodesOf(t, data, func(n ndb.Node) bool { return n.NID.Type() == ndb.NIDTypeNormalMessage })
	pick := func() (ndb.Node, ndb.Node) {
		p := r.Perm(len(msgs))
		return msgs[p[0]], msgs[p[1]]
	}
	folderNamed := func(name string) ndb.NID {
		e, _ := edit(t, data)
		defer e.Close()
		return folderByName(t, e, name)
	}
	ref := func(db *ndb.Editor, ids ...ndb.BID) {
		for _, id := range ids {
			must(t, db.AddRef(id))
		}
	}
	switch storeKinds[kind] {
	case "shared-counted", "shared-uncounted", "shared-counted-many":
		n := 1
		if storeKinds[kind] == "shared-counted-many" {
			n = 4
		}
		data = damage(t, data, func(db *ndb.Editor) {
			p := r.Perm(len(msgs))
			a := msgs[p[0]]
			for _, i := range p[1 : n+1] {
				b := msgs[i]
				if storeKinds[kind] != "shared-uncounted" {
					ref(db, a.Data, a.Sub)
				}
				must(t, db.SetNode(ndb.Node{NID: b.NID, Data: a.Data, Sub: a.Sub, Parent: b.Parent}))
			}
		})
	case "overcounted":
		data = damage(t, data, func(db *ndb.Editor) {
			for _, m := range msgs {
				ref(db, m.Data, m.Sub)
			}
		})
	case "shared-subtree":
		a, b := pick()
		data = damage(t, data, func(db *ndb.Editor) {
			ref(db, a.Sub)
			must(t, db.SetNode(ndb.Node{NID: b.NID, Data: b.Data, Sub: a.Sub, Parent: b.Parent}))
		})
	case "shared-table":
		inbox, old := folderNamed("Inbox"), folderNamed("Old")
		data = damage(t, data, func(db *ndb.Editor) {
			typ := []ndb.NIDType{ndb.NIDTypeContentsTable, ndb.NIDTypeAssocContentsTable}[r.IntN(2)]
			a, _, err := db.Node(inbox&^31 | ndb.NID(typ))
			must(t, err)
			b, _, err := db.Node(old&^31 | ndb.NID(typ))
			must(t, err)
			ref(db, a.Data, a.Sub)
			must(t, db.SetNode(ndb.Node{NID: b.NID, Data: a.Data, Sub: a.Sub, Parent: b.Parent}))
		})
	case "orphans":
		a, b := pick()
		data = damage(t, data, func(db *ndb.Editor) {
			_, err := db.SetParent(a.NID, ndb.NID(0x7777<<5|2))
			must(t, err)
			ref(db, b.Data, b.Sub)
			must(t, db.SetNode(ndb.Node{NID: ndb.NID(0x6000<<5 | 4), Data: b.Data, Sub: b.Sub, Parent: ndb.NID(0x7777<<5 | 2)}))
			must(t, db.SetNode(ndb.Node{NID: ndb.NID(0x6001<<5 | 4), Data: b.Data, Sub: b.Sub, Parent: ndb.NID(0x122)}))
			ref(db, b.Data, b.Sub)
		})
	case "lost-block":
		// A store whose messages all came out small has no block to lose.
		data, _ = loseBlockIfAny(t, data)
	case "lost-subnode", "attach-shared", "attach-uncounted":
		var target ndb.Node
		var entries ndb.Subnodes
		f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
		must(t, err)
		for _, i := range r.Perm(len(msgs)) {
			m := msgs[i]
			list, err := f.Subnodes(m.Sub)
			must(t, err)
			if len(list) >= 2 {
				target, entries = m, slices.Clone(list)
				if storeKinds[kind] == "lost-subnode" || len(entries) >= 3 {
					break
				}
			}
		}
		// Messages that all came out small offer no two subnodes to work on.
		if entries == nil {
			break
		}
		data = damage(t, data, func(db *ndb.Editor) {
			p := r.Perm(len(entries))
			x, y := p[0], p[1]
			if storeKinds[kind] == "lost-subnode" {
				// One entry names data that is not there.
				for i, s := range entries {
					if i != x {
						ref(db, s.Data)
					}
					ref(db, s.Sub)
				}
				entries[x].Data = 0xffff00
			} else {
				entries[y].Data, entries[y].Sub = entries[x].Data, entries[x].Sub
				for i, s := range entries {
					if i != y || storeKinds[kind] == "attach-shared" {
						ref(db, s.Data, s.Sub)
					}
				}
			}
			sub, err := db.Blocks().Subnodes(entries)
			must(t, err)
			must(t, db.SetNode(ndb.Node{NID: target.NID, Data: target.Data, Sub: sub, Parent: target.Parent}))
		})
	case "hierarchy-twice":
		ar, sent := folderNamed("Archive"), folderNamed("Sent")
		data = damage(t, data, func(db *ndb.Editor) {
			a, _, err := db.Node(ar&^31 | ndb.NID(ndb.NIDTypeHierarchyTable))
			must(t, err)
			b, _, err := db.Node(sent&^31 | ndb.NID(ndb.NIDTypeHierarchyTable))
			must(t, err)
			ref(db, a.Data, a.Sub)
			must(t, db.SetNode(ndb.Node{NID: b.NID, Data: a.Data, Sub: a.Sub, Parent: b.Parent}))
		})
	case "folder-shared":
		ar, sent := folderNamed("Archive"), folderNamed("Sent")
		data = damage(t, data, func(db *ndb.Editor) {
			a, _, err := db.Node(ar)
			must(t, err)
			b, _, err := db.Node(sent)
			must(t, err)
			ref(db, a.Data, a.Sub)
			must(t, db.SetNode(ndb.Node{NID: b.NID, Data: a.Data, Sub: a.Sub, Parent: b.Parent}))
		})
	case "leaf-shared", "leaf-repeated":
		f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
		must(t, err)
		var trees []ndb.Block
		for b, err := range f.Blocks(0) {
			must(t, err)
			if !b.BID.IsInternal() {
				continue
			}
			raw, err := f.ReadBlock(b)
			must(t, err)
			if raw[0] == 1 && raw[1] == 1 && raw[2] >= 2 {
				trees = append(trees, b)
			}
		}
		if len(trees) >= 2 {
			p := r.Perm(len(trees))
			from, to := trees[p[0]], trees[p[1]]
			if storeKinds[kind] == "leaf-repeated" {
				from = to
			}
			data = bytes.Clone(data)
			copy(data[to.Offset+16:to.Offset+24], data[from.Offset+8:from.Offset+16])
			trailer := to.Offset + int64(ndb.Unicode.BlockExtent(to.Size)) - 16
			binary.LittleEndian.PutUint32(data[trailer+4:], ndb.CRC(0, data[to.Offset:to.Offset+int64(to.Size)]))
		} else {
		}
	case "search-twin":
		// A search folder with the index of a normal folder, sharing its data.
		old := folderNamed("Old")
		data = damage(t, data, func(db *ndb.Editor) {
			a, _, err := db.Node(old)
			must(t, err)
			ref(db, a.Data, a.Sub)
			must(t, db.SetNode(ndb.Node{NID: old&^31 | ndb.NID(ndb.NIDTypeSearchFolder), Data: a.Data, Sub: a.Sub, Parent: old}))
		})
	}
	return data, storeKinds[kind]
}

var opNames = []string{"add", "add-assoc", "move", "delete", "replace", "subject", "delprop", "named", "folderprop", "rename", "mkdir", "mvdir", "rmdir", "commit", "rollback", "replace-new"}

type model struct {
	parent                            map[ndb.NID]ndb.NID
	added, moved, changed, gone, dirs map[ndb.NID]bool
	added2                            map[ndb.NID]string // what replace-identity or subject must still read
}

func newModel(s state) *model {
	return &model{maps.Clone(s.parent), map[ndb.NID]bool{}, map[ndb.NID]bool{}, map[ndb.NID]bool{}, map[ndb.NID]bool{}, map[ndb.NID]bool{}, map[ndb.NID]string{}}
}

func (m *model) under(id, top ndb.NID) bool {
	seen := map[ndb.NID]bool{}
	for !seen[id] {
		if id == top {
			return true
		}
		seen[id] = true
		p, ok := m.parent[id]
		if !ok {
			return false
		}
		id = p
	}
	return false
}

// kept is a message of the editor kept unread, and what it held when read.
type kept struct {
	m     *pst.Message
	whole string
}

// sequence runs one random session and checks it.
func sequence(t *testing.T, kind int, steer []byte) {
	r := rand.New(&choices{steer, rand.NewPCG(uint64(kind), uint64(len(steer)))})
	data, name := inject(t, base(t, r), kind, r)
	d := &disk{recorded: recorded{data: bytes.Clone(data)}}
	e, err := pst.NewEditor(d, int64(len(data)), stamped, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
	if err != nil {
		return
	}
	defer e.Close()
	before := take(t, data)
	defects, err := defectsOf(t, data)
	must(t, err)
	md := newModel(before)
	// stale are folders whose hierarchy row disagreed with their node from
	// the start.
	stale := map[ndb.NID]bool{}
	adjusted := name != "honest" && name != "shared-counted" && name != "overcounted"
	if name == "folder-shared" {
		for id := range before.props {
			e2, _ := edit(t, data, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
			if info, err := e2.Folder(id); err == nil && info.Name == "Archive" {
				stale[id] = true
			}
			e2.Close()
		}
	}
	var trace []string
	var ws []window
	lastState := wholeState(data)
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("kind %d (%s): %s\n trace: %s", kind, name, fmt.Sprintf(format, args...), strings.Join(trace, " "))
	}
	commit := func() {
		from := len(d.log)
		if err := e.Commit(); err != nil {
			trace = append(trace, "commit-failed:"+err.Error())
			if err := e.Rollback(); err != nil {
				fail("rollback after failed commit: %v", err)
			}
			md = newModel(before)
			if got := wholeState(d.data); got != lastState {
				fail("a failed commit changed the file")
			}
			return
		}
		if name == "honest" || name == "shared-counted" || name == "overcounted" {
			sound(t, d.data)
		}
		after := take(t, d.data)
		compare(fail, before, after, md, stale)
		now, err := defectsOf(t, d.data)
		if err != nil {
			fail("cannot be reopened: %v", err)
		}
		for k, n := range now {
			if n > defects[k] {
				fail("new defect %s: %d, was %d", k, n, defects[k])
			}
		}
		next := wholeState(d.data)
		ws = append(ws, window{from, len(d.log), lastState, next})
		lastState, defects, before = next, now, after
		md = newModel(before)
	}
	var held []*kept
	for range 4 + r.IntN(20) {
		var msgs, dirs []ndb.NID
		for _, id := range slices.Sorted(maps.Keys(md.parent)) {
			if isMessage(id) {
				msgs = append(msgs, id)
			}
		}
		dirs = e.Folders()
		pickM := func() ndb.NID {
			if len(msgs) == 0 {
				return 0
			}
			return msgs[r.IntN(len(msgs))]
		}
		// Mostly the folders under the mail top.
		var mine []ndb.NID
		for _, id := range dirs {
			if id != e.IPMSubtree() && md.under(id, e.IPMSubtree()) {
				mine = append(mine, id)
			}
		}
		pickD := func() ndb.NID {
			if len(mine) > 0 && r.IntN(8) != 0 {
				return mine[r.IntN(len(mine))]
			}
			return dirs[r.IntN(len(dirs))]
		}
		op := r.IntN(len(opNames))
		if (opNames[op] == "rmdir" || opNames[op] == "commit" || opNames[op] == "rollback") && r.IntN(3) != 0 {
			op = r.IntN(9)
		}
		var err error
		var what string
		switch opNames[op] {
		case "add", "add-assoc":
			f := pickD()
			var id ndb.NID
			msg := rich(r, fmt.Sprint("new", len(trace)), 0)
			if opNames[op] == "add" {
				id, err = e.AddMessage(f, msg)
			} else {
				id, err = e.AddAssociatedMessage(f, msg)
			}
			what = fmt.Sprintf("%x->%x", f, id)
			if err == nil {
				if _, ok := md.parent[id]; ok {
					fail("new identifier %x is taken", id)
				}
				md.parent[id], md.added[id] = f, true
			}
		case "move":
			id, f := pickM(), pickD()
			err = e.MoveMessage(id, f)
			what = fmt.Sprintf("%x->%x", id, f)
			if err == nil && md.parent[id] != f {
				md.parent[id], md.moved[id] = f, true
			}
		case "delete":
			id := pickM()
			err = e.DeleteMessage(id)
			what = fmt.Sprintf("%x", id)
			if err == nil {
				delete(md.parent, id)
				md.gone[id] = true
			}
		case "replace", "subject", "delprop", "named", "replace-new":
			id := pickM()
			what = fmt.Sprintf("%x", id)
			var expect string
			m, merr := e.Message(id)
			skip := []mapi.ID{}
			switch opNames[op] {
			case "subject":
				skip = []mapi.ID{0x0037, 0x0e1d, 0x0070}
			case "delprop":
				skip = []mapi.ID{0x1013}
			}
			if merr == nil {
				expect = logicalObject(adjusted, &m.Object, skip...) + logicalRest(adjusted, m.Message)
			}
			switch opNames[op] {
			case "replace":
				if merr != nil {
					continue
				}
				err = e.ReplaceMessage(id, m.Message)
			case "replace-new":
				err = e.ReplaceMessage(id, rich(r, "rep", 0))
				expect = ""
			case "subject":
				err = e.SetProperties(id, mapi.String(mapi.PidTagSubject, "changed"))
			case "delprop":
				err = e.DeleteProperties(id, mapi.ID(0x1013))
			case "named":
				err = e.SetProperties(id, mapi.NewProperty(mapi.PropertyName{Set: mapi.GUID{9, 9}, LID: uint32(r.IntN(4))}, mapi.TypeInt32, []byte{1, 0, 0, 0}))
				expect = ""
			}
			if err == nil {
				md.changed[id] = true
				delete(md.added2, id)
				if expect != "" && merr == nil {
					after, aerr := e.Message(id)
					if aerr != nil {
						fail("%s %x: unreadable after: %v", opNames[op], id, aerr)
					}
					if got := logicalObject(adjusted, &after.Object, skip...) + logicalRest(adjusted, after.Message); got != expect {
						fail("%s %x reads differently\n was %s\n now %s", opNames[op], id, expect, got)
					}
				}
			}
		case "folderprop":
			f := pickD()
			what = fmt.Sprintf("%x", f)
			if err = e.SetProperties(f, mapi.String(mapi.ID(0x3004), "comment")); err == nil {
				md.dirs[f] = true
			}
		case "rename":
			f := pickD()
			what = fmt.Sprintf("%x", f)
			if err = e.RenameFolder(f, fmt.Sprint("renamed", len(trace))); err == nil {
				md.dirs[f] = true
			}
		case "mkdir":
			f := pickD()
			var id ndb.NID
			id, err = e.CreateFolder(f, fmt.Sprint("made", len(trace)), "")
			what = fmt.Sprintf("%x->%x", f, id)
			if err == nil {
				if _, ok := md.parent[id]; ok {
					fail("new folder identifier %x is taken", id)
				}
				md.parent[id], md.added[id] = f, true
			}
		case "mvdir":
			f, to := pickD(), pickD()
			what = fmt.Sprintf("%x->%x", f, to)
			if err = e.MoveFolder(f, to); err == nil && md.parent[f] != to {
				md.parent[f], md.moved[f] = to, true
			}
		case "rmdir":
			f := pickD()
			what = fmt.Sprintf("%x", f)
			var lost []ndb.NID
			for id := range md.parent {
				if md.under(id, f) {
					lost = append(lost, id)
				}
			}
			if err = e.DeleteFolder(f); err == nil {
				for _, id := range lost {
					delete(md.parent, id)
					md.gone[id] = true
				}
			}
		case "commit":
			commit()
		case "rollback":
			if err = e.Rollback(); err == nil {
				md = newModel(before)
			}
		}
		if err != nil {
			if (name == "honest" || name == "shared-counted" || name == "overcounted") && (errors.Is(err, ltp.ErrRewrite) || errors.Is(err, pst.ErrMembership) || opNames[op] == "replace" && errors.Is(err, pst.ErrLossy)) {
				fail("%s(%s) refused on an honest store: %v", opNames[op], what, err)
			}
			trace = append(trace, fmt.Sprintf("%s(%s)!%v", opNames[op], what, err))
			if opNames[op] == "rollback" {
				fail("rollback: %v", err)
			}
		} else {
			trace = append(trace, fmt.Sprintf("%s(%s)", opNames[op], what))
		}

		// A message is kept unread across what follows, and used later.
		switch r.IntN(8) {
		case 0:
			id := pickM()
			fresh, err := e.Message(id)
			if err != nil {
				break
			}
			m, err := e.Message(id)
			must(t, err)
			h := &kept{m, logicalObject(adjusted, &fresh.Object) + logicalRest(adjusted, fresh.Message)}
			if len(held) < 3 {
				held = append(held, h)
			} else {
				held[r.IntN(3)] = h
			}
			trace = append(trace, fmt.Sprintf("hold(%x)", id))
		case 1, 2:
			if len(held) == 0 {
				break
			}
			h := held[r.IntN(len(held))]
			// The folders may have changed with what was just done.
			folders := e.Folders()
			var id ndb.NID
			var err error
			use := r.IntN(4)
			switch use {
			case 0:
				// Only the lists, which later uses then have.
				_, rerr := h.m.RecipientTable()
				_, aerr := h.m.AttachmentTable()
				trace = append(trace, fmt.Sprintf("peek(%x)%v,%v", h.m.ID, rerr, aerr))
			case 1:
				got := logicalObject(adjusted, &h.m.Object) + logicalRest(adjusted, h.m.Message)
				stale := strings.Contains(got, pst.ErrStale.Error())
				if !adjusted && got != h.whole && !stale {
					fail("held %x reads short without an error\n was %s\n now %s", h.m.ID, h.whole, got)
				}
				// Writers ask this, and must hear it too.
				if stale && !errors.Is(h.m.Stale(), pst.ErrStale) {
					fail("held %x is stale and says %v", h.m.ID, h.m.Stale())
				}
				trace = append(trace, fmt.Sprintf("read(%x)", h.m.ID))
			case 2:
				f := folders[r.IntN(len(folders))]
				id, err = e.AddMessage(f, h.m.Message)
				if err == nil {
					md.parent[id], md.added[id] = f, true
				}
				trace = append(trace, fmt.Sprintf("add-held(%x->%x)%v", h.m.ID, id, err))
			case 3:
				id = h.m.ID
				if _, ok := md.parent[id]; !ok || r.IntN(2) == 0 {
					for _, other := range slices.Sorted(maps.Keys(md.parent)) {
						if isMessage(other) && r.IntN(3) == 0 {
							id = other
						}
					}
				}
				err = e.ReplaceMessage(id, h.m.Message)
				if err == nil {
					md.changed[id] = true
				}
				trace = append(trace, fmt.Sprintf("replace-held(%x with %x)%v", id, h.m.ID, err))
			}
			if use >= 2 && err == nil && !adjusted {
				after, aerr := e.Message(id)
				if aerr != nil {
					fail("held %x: unreadable after: %v", id, aerr)
				}
				if got := logicalObject(adjusted, &after.Object) + logicalRest(adjusted, after.Message); got != h.whole {
					fail("held %x stored short as %x\n was %s\n now %s", h.m.ID, id, h.whole, got)
				}
			}
		}
	}
	commit()
	// Stops at any write.
	for range 12 {
		state, cut := powerCut(data, d.log, r)
		got := wholeState(state)
		if !slices.Contains(allowed(ws, cut), got) && len(ws) > 0 {
			fail("cut after %d of %d events: %q is neither state %v", cut, len(d.log), got, allowed(ws, cut))
		}
	}
}

func compare(fail func(string, ...any), a, b state, md *model, stale map[ndb.NID]bool) {
	// The nodes of folders and messages are exactly those the edits leave.
	for id, p := range md.parent {
		got, ok := b.parent[id]
		if !ok {
			fail("node %x is gone", id)
		}
		if got != p {
			fail("node %x is under %x, not %x", id, got, p)
		}
	}
	for id := range b.parent {
		if _, ok := md.parent[id]; !ok {
			fail("node %x should be gone or never was", id)
		}
	}
	// What no edit addressed reads the same.
	for id, h := range a.nodes {
		if md.changed[id] || md.gone[id] || id == ndb.NIDNameToIDMap {
			continue
		}
		if b.nodes[id] != h {
			fail("content of node %x changed (%s -> %q)", id, h, b.nodes[id])
		}
	}
	for id, p := range a.props {
		if md.dirs[id] || md.gone[id] {
			continue
		}
		if b.props[id] != p {
			fail("folder %x properties changed\n %s\n %s", id, p, b.props[id])
		}
	}
	for table, rows := range a.rows {
		folder := table&^31 | ndb.NID(ndb.NIDTypeNormalFolder)
		now, ok := b.rows[table]
		if !ok {
			search := table&^31 | ndb.NID(ndb.NIDTypeSearchFolder)
			_, f1 := b.parent[folder]
			_, f2 := b.parent[search]
			if f1 || f2 {
				fail("table %x is gone", table)
			}
			continue
		}
		for id, cells := range rows {
			n := ndb.NID(id)
			if stale[n] || md.changed[n] || md.gone[n] || md.moved[n] || md.dirs[n] || md.added[n] {
				continue
			}
			if now[id] != cells {
				fail("table %x row %x changed\n %s\n %s", table, id, cells, now[id])
			}
		}
		for id := range now {
			n := ndb.NID(id)
			if _, had := rows[id]; !had && !md.added[n] && !md.moved[n] && !md.changed[n] {
				fail("table %x gained row %x", table, id)
			}
		}
	}
	// What was added or moved is listed where it is.
	for id, p := range md.parent {
		if !md.added[id] && !md.moved[id] {
			continue
		}
		typ := ndb.NIDTypeContentsTable
		if id.Type() == ndb.NIDTypeAssocMessage {
			typ = ndb.NIDTypeAssocContentsTable
		} else if isFolder(id) {
			typ = ndb.NIDTypeHierarchyTable
		}
		if _, ok := b.rows[p&^31|ndb.NID(typ)][uint32(id)]; !ok {
			fail("%x is not listed in %x", id, p)
		}
	}
}

// FuzzEditSession edits a store that a byte string chooses, sound, shared or
// damaged, and compares every commit with a model of what was asked for.
func FuzzEditSession(f *testing.F) {
	for kind := range len(storeKinds) {
		f.Add(byte(kind), []byte{})
	}
	// Steering that keeps every size small: a store with no data tree to lose.
	// The same steering leaves no message with two subnodes.
	for _, kind := range []string{"lost-block", "lost-subnode", "attach-shared", "attach-uncounted"} {
		f.Add(byte(slices.Index(storeKinds, kind)), bytes.Repeat([]byte{'Q'}, 512))
	}
	f.Fuzz(func(t *testing.T, kind byte, steer []byte) {
		sequence(t, int(kind)%len(storeKinds), steer)
	})
}
