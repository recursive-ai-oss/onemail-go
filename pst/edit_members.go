package pst

import (
	"fmt"
	"maps"
	"slices"

	"recursiveai.org/go/onemail/pst/internal/ndbhook"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// A message or folder is in a folder twice over: its node names the folder as
// its parent, and a table of the folder lists it (MS-PST sections 2.4.4 and
// 2.4.5). Deleting a folder goes by the one and listing by the other, so where
// they disagree a delete or move could take what another folder shows.

// checkMembership compares the two for every message and folder of the file. A
// search folder's results only point at messages of other folders and are not
// compared. What disagrees counts as damage.
func (e *Editor) checkMembership() error {
	type entry struct {
		parent ndb.NID
		listed bool
	}
	nodes := map[ndb.NID]*entry{}
	folders := map[ndb.NID]bool{}
	for n, err := range e.db.File().Nodes(0) {
		if err != nil {
			return err
		}
		switch n.NID.Type() {
		case ndb.NIDTypeNormalFolder, ndb.NIDTypeSearchFolder:
			folders[n.NID] = true
		case ndb.NIDTypeNormalMessage, ndb.NIDTypeAssocMessage:
		default:
			continue
		}
		nodes[n.NID] = &entry{parent: n.Parent}
	}
	e.astray = map[ndb.NID][]ndb.NID{}
	astray := func(id ndb.NID, places ...ndb.NID) {
		e.astray[id] = append(e.astray[id], places...)
	}
	tables := []struct {
		table ndb.NIDType
		holds []ndb.NIDType
	}{
		{ndb.NIDTypeHierarchyTable, []ndb.NIDType{ndb.NIDTypeNormalFolder, ndb.NIDTypeSearchFolder}},
		{ndb.NIDTypeContentsTable, []ndb.NIDType{ndb.NIDTypeNormalMessage}},
		{ndb.NIDTypeAssocContentsTable, []ndb.NIDType{ndb.NIDTypeAssocMessage}},
	}
	for _, f := range slices.Sorted(maps.Keys(folders)) {
		// A search folder with the index of a normal folder has no tables of
		// these types to itself.
		if f.Type() == ndb.NIDTypeSearchFolder && folders[sibling(f, ndb.NIDTypeNormalFolder)] {
			continue
		}
		for _, t := range tables {
			id := sibling(f, t.table)
			if _, ok, err := e.db.Node(id); err != nil {
				return err
			} else if !ok {
				continue
			}
			err := e.store.rows(id, func(_ *reading, _ *ltp.TableContext, row ltp.Row) (bool, error) {
				child := ndb.NID(row.ID())
				switch n := nodes[child]; {
				case n == nil || !slices.Contains(t.holds, child.Type()):
					astray(child, f)
				case n.parent != f:
					astray(child, f, n.parent)
				default:
					n.listed = true
				}
				return true, nil
			})
			if err != nil {
				return err
			}
		}
	}
	e.home = map[ndb.NID]ndb.NID{}
	for id, n := range nodes {
		if folders[id] && n.listed && e.astray[id] != nil && id != ndb.NIDRootFolder {
			e.home[id] = n.parent
		}
		// The root folder is its own parent. What is under no folder at all is
		// in no table and out of the editor's reach.
		if !n.listed && id != ndb.NIDRootFolder && folders[n.parent] {
			astray(id, n.parent)
		}
	}
	e.placeHome()
	return ndbhook.CountDamage(e.db, len(e.astray))
}

// placeHome puts each folder of e.home under that folder. The walk over the
// hierarchy tables takes a folder where it is listed first, which may not be
// where it is, and which a move of another folder can change; a change must go
// to the row in its own folder's table. A folder that names one below itself
// stays where it was: the folders must remain a tree.
func (e *Editor) placeHome() {
	left := map[*editFolder]bool{}
	var came []*editFolder
	for _, id := range slices.Sorted(maps.Keys(e.home)) {
		f, p := e.folders[id], e.folders[e.home[id]]
		if f == nil || p == nil || f.parent == p.id || e.within(p, f) {
			continue
		}
		if old := e.folders[f.parent]; old != nil {
			left[old] = true
		}
		f.parent = p.id
		came = append(came, f)
	}
	for p := range left {
		p.children = slices.DeleteFunc(p.children, func(c ndb.NID) bool { return e.folders[c].parent != p.id })
	}
	for _, f := range came {
		p := e.folders[f.parent]
		p.children = append(p.children, f.id)
	}
}

// within reports whether f is the folder top or below it.
func (e *Editor) within(f, top *editFolder) bool {
	for f != nil && f != top && f.id != f.parent {
		f = e.folders[f.parent]
	}
	return f == top
}

// inPlace refuses to delete or move what the tables and its node place
// differently.
func (e *Editor) inPlace(id ndb.NID) error {
	if _, ok := e.astray[id]; ok {
		return fmt.Errorf("%w: %#x", ErrMembership, uint32(id))
	}
	return nil
}

// noneAstray refuses to delete folders if anything listed in one of them, or
// naming one as its folder, is placed differently elsewhere.
func (e *Editor) noneAstray(gone map[ndb.NID]bool) error {
	for _, id := range slices.Sorted(maps.Keys(e.astray)) {
		if gone[id] || slices.ContainsFunc(e.astray[id], func(f ndb.NID) bool { return gone[f] }) {
			return fmt.Errorf("%w: %#x", ErrMembership, uint32(id))
		}
	}
	return nil
}

// allocate takes an identifier that no node has and no table wrongly lists.
func (e *Editor) allocate(t ndb.NIDType) (ndb.NID, error) {
	for {
		id, err := e.db.AllocateNID(t)
		if _, taken := e.astray[id]; err != nil || !taken {
			return id, err
		}
	}
}
