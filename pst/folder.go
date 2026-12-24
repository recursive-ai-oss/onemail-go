package pst

import (
	"errors"
	"io"
	"iter"
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// Folder is a folder of a [Store].
type Folder struct {
	// ID is the folder's node.
	ID ndb.NID
	// Name is the folder's display name. The root folder's is usually "".
	Name string
	// Depth is the number of folders above, 0 for the root folder.
	Depth int
	// Search reports a search folder, which only points at messages that are
	// in other folders.
	Search bool

	store    *Store
	props    mapi.Object
	parent   *Folder
	children []*Folder
}

// Path returns the names from below the root folder down to this one, each as
// stored, since a name may itself hold "/"; nil for the root folder.
func (f *Folder) Path() []string {
	if f.Depth == 0 {
		return nil
	}
	path := make([]string, f.Depth)
	for at := f; at.parent != nil; at = at.parent {
		path[at.Depth-1] = at.Name
	}
	return path
}

// Parent returns the folder holding this one, nil for the root folder.
func (f *Folder) Parent() *Folder { return f.parent }

// Subfolders returns the folders this one holds, in the order the store lists
// them.
func (f *Folder) Subfolders() []*Folder { return slices.Clone(f.children) }

// Properties returns the folder's properties.
func (f *Folder) Properties() *mapi.Object { return &f.props }

// ContainerClass returns the class of the items the folder is meant for, such
// as "IPF.Note", or "".
func (f *Folder) ContainerClass() string {
	s, _ := f.props.String(mapi.PidTagContainerClass)
	return s
}

// ContentCount returns the number of messages the folder states it holds, 0
// when it states none. The listing may differ in a damaged store.
func (f *Folder) ContentCount() int {
	n, _ := f.props.Int32(mapi.PidTagContentCount)
	return max(int(n), 0)
}

// Messages lists the folder's messages in the order of its contents table,
// reading each as it is reached. A search folder has none of its own: see
// [Folder.SearchResults]. A message that cannot be read is left out, with a
// defect. An error is an I/O failure and ends the sequence.
func (f *Folder) Messages() iter.Seq2[*Message, error] {
	if f.Search {
		return func(func(*Message, error) bool) {}
	}
	return f.list(ndb.NIDTypeContentsTable, nil)
}

// Associated lists the folder's associated messages: rules, views and other
// settings a mail program keeps in the folder and does not show (MS-OXCMSG
// section 1.5).
func (f *Folder) Associated() iter.Seq2[*Message, error] {
	if f.Search {
		return func(func(*Message, error) bool) {}
	}
	return f.list(ndb.NIDTypeAssocContentsTable, nil)
}

// SearchResults lists the messages a search folder points at, as last stored.
// Each is a message of another folder. Other folders have none.
func (f *Folder) SearchResults() iter.Seq2[*Message, error] {
	if !f.Search {
		return func(func(*Message, error) bool) {}
	}
	return f.list(ndb.NIDTypeSearchContentsTable, nil)
}

// table returns the node of one of the folder's tables, which shares the
// folder's node index (MS-PST section 2.4.4).
func (f *Folder) table(t ndb.NIDType) ndb.NID { return f.ID&^0x1f | ndb.NID(t) }

// maxRows bounds the rows read of one table, or of all hierarchy tables
// together. Every object listed has an entry of at least 16 bytes in the node
// B-tree, so more rows than that can only repeat.
func (s *Store) maxRows() int64 { return s.f.Size()/16 + 16 }

// rows reads the rows of the table at a node, in matrix order.
func (s *Store) rows(id ndb.NID, yield func(*reading, *ltp.TableContext, ltp.Row) (bool, error)) error {
	r, err := s.node(id)
	if r == nil || err != nil {
		return err
	}
	tc, err := r.table()
	if tc == nil || err != nil {
		return err
	}
	defer r.done()
	for i := range tc.Len() {
		if int64(i) >= s.maxRows() {
			r.report(DefectLimitReached)
			break
		}
		row, ok, err := tc.Row(i)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if more, err := yield(r, tc, row); !more || err != nil {
			return err
		}
	}
	return nil
}

// list reads the messages a contents table names. seen, when not nil, holds
// those listed by earlier folders, which are passed over.
func (f *Folder) list(table ndb.NIDType, seen map[ndb.NID]bool) iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		s := f.store
		var index, rows int64
		node := f.table(table)
		// A table is not opened once the store has no rows left for it.
		if s.walk.rowsSpent(node) {
			s.log.add(defect(DefectLimitReached), node, 0)
			return
		}
		here := map[ndb.NID]bool{}
		err := s.rows(node, func(r *reading, tc *ltp.TableContext, row ltp.Row) (bool, error) {
			if rows++; !s.walk.take(node, spent{rows: rows}) {
				r.report(DefectLimitReached)
				return false, nil
			}
			id := ndb.NID(row.ID())
			if here[id] || seen[id] {
				r.report(DefectDuplicateListing)
				return true, nil
			}
			here[id] = true
			if seen != nil {
				seen[id] = true
			}
			n, ok, err := s.f.Node(id)
			if err != nil {
				return false, err
			}
			if !ok {
				s.log.add(defect(DefectNodeNotFound), id, 0)
				return true, nil
			}
			folder := f
			if f.Search {
				folder = s.byID[n.Parent]
			} else if n.Parent != f.ID && !s.walk.lists(id, f.ID) {
				r.report(DefectDuplicateListing)
				return true, nil
			}
			m, err := s.message(n, folder, index, func() ([]mapi.Property, error) { return r.listedRow(tc, row) })
			if m == nil || err != nil {
				return err == nil, err
			}
			index++
			return yield(m, nil), nil
		})
		if err != nil {
			yield(nil, err)
		}
	}
}

// rowColumns are the columns of a contents table that a message is listed by
// when a limit keeps it from being read: class, subject, sender, times, flags,
// size and the recipients shown.
var rowColumns = []uint16{0x001a, 0x0017, 0x0037, 0x0039, 0x0042, 0x0c1a, 0x0e03, 0x0e04, 0x0e06, 0x0e07, 0x0e08}

// maxRowText is the most of one cell kept of such a row. Rows may share their
// values, so what each takes is bounded.
const maxRowText = 1024

// listedRow reads those cells of a row that the table holds itself.
func (r *reading) listedRow(tc *ltp.TableContext, row ltp.Row) ([]mapi.Property, error) {
	var props []mapi.Property
	for _, id := range rowColumns {
		c, ok := tc.Column(id)
		if !ok {
			continue
		}
		v, ok := row.Cell(c)
		if !ok || v.Storage() == ltp.InSubnode {
			continue
		}
		raw, err := v.Bytes()
		if err != nil {
			if errors.Is(err, item.ErrLimit) {
				continue
			}
			return nil, err
		}
		if raw == nil {
			continue
		}
		if len(raw) > maxRowText {
			raw = slices.Clone(raw[:maxRowText])
		}
		p, ok, err := r.made(c.ID, c.Type, raw)
		if err != nil {
			return nil, err
		}
		if ok {
			props = append(props, p)
		}
	}
	return props, nil
}

// readFolders walks the hierarchy tables from the root folder.
func (s *Store) readFolders() error {
	type pending struct {
		id     ndb.NID
		name   string
		parent *Folder
	}
	s.byID = make(map[ndb.NID]*Folder)
	stack := []pending{{id: ndb.NIDRootFolder}}
	var rows int64
	for len(stack) > 0 {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if s.byID[next.id] != nil {
			// A folder listed under itself is a loop; one listed again
			// elsewhere is only listed twice.
			c := DefectDuplicateListing
			for p := next.parent; p != nil; p = p.parent {
				if p.ID == next.id {
					c = DefectFolderLoop
					break
				}
			}
			s.log.add(defect(c), next.id, 0)
			continue
		}
		if len(s.folders) >= s.limits.MaxFolders {
			s.log.add(defect(DefectLimitReached), next.id, 0)
			break
		}
		r, err := s.node(next.id)
		if err != nil {
			return err
		}
		if r == nil {
			continue
		}
		f := &Folder{ID: next.id, Name: next.name, parent: next.parent, store: s,
			Search: next.id.Type() == ndb.NIDTypeSearchFolder}
		if p := next.parent; p != nil {
			f.Depth = p.Depth + 1
		}
		// A folder whose properties cannot be read is kept, under the name
		// its parent's table gives it, so that its contents are not lost.
		var pc *ltp.PropertyContext
		if r.charge(&s.folderBudget) {
			if pc, err = r.context(); err != nil {
				return err
			}
		}
		if pc != nil {
			props, err := r.properties(pc)
			if err != nil {
				return err
			}
			r.done()
			f.props.Props = mapi.NewBag(props...)
			if name, ok := f.props.String(mapi.PidTagDisplayName); ok {
				f.Name = name
			}
		}
		f.Name = s.cutName(f.Name, f.ID)
		s.byID[f.ID] = f
		s.folders = append(s.folders, f)
		if p := f.parent; p != nil {
			p.children = append(p.children, f)
		}
		if f.Search {
			continue
		}
		first := len(stack)
		err = s.rows(f.table(ndb.NIDTypeHierarchyTable), func(r *reading, tc *ltp.TableContext, row ltp.Row) (bool, error) {
			if rows++; rows > s.maxRows() || f.Depth >= s.limits.MaxFolderDepth {
				r.report(DefectLimitReached)
				return false, nil
			}
			child := pending{id: ndb.NID(row.ID()), parent: f}
			if t := child.id.Type(); t != ndb.NIDTypeNormalFolder && t != ndb.NIDTypeSearchFolder {
				s.log.add(defect(DefectNodeNotFound), child.id, 0)
				return true, nil
			}
			if c, ok := tc.Column(uint16(mapi.PidTagDisplayName)); ok {
				if v, ok := row.Cell(c); ok {
					if child.name, err = s.rowName(r, c, v, child.id); err != nil {
						return false, err
					}
				}
			}
			stack = append(stack, child)
			return true, nil
		})
		if err != nil {
			return err
		}
		// The first listed is taken first.
		slices.Reverse(stack[first:])
	}
	return nil
}

// rowName returns the name a hierarchy table row gives a folder, cut as
// [Store.cutName] cuts it. Of a name held outside the heap, which is far longer
// than any folder's, only the start is read: every row may name the same one.
func (s *Store) rowName(r *reading, c ltp.Column, v ltp.Value, id ndb.NID) (string, error) {
	var p mapi.Property
	var ok bool
	var err error
	if most := s.limits.MaxFolderName; v.Storage() == ltp.InSubnode && c.Type != mapi.TypeObject && most < 1<<20 {
		rc, openErr := v.Open()
		if errorIsUnreadable(openErr) {
			r.report(DefectValueUnreadable)
			return "", nil
		}
		if openErr != nil {
			return "", openErr
		}
		defer rc.Close()
		// Two bytes of UTF-16 make at least one of UTF-8, so this is enough to
		// tell a name that is too long.
		raw, readErr := io.ReadAll(io.LimitReader(rc, int64(2*most+4)))
		if errorIsUnreadable(readErr) {
			r.report(DefectValueUnreadable)
			return "", nil
		}
		if readErr != nil {
			return "", readErr
		}
		p, ok, err = r.made(c.ID, c.Type, raw)
	} else {
		p, ok, err = r.property(c.ID, c.Type, v)
	}
	if !ok || err != nil {
		return "", err
	}
	o := mapi.Object{Props: mapi.NewBag(p)}
	name, _ := o.String(mapi.PidTagDisplayName)
	// The name may be all that is kept of the value it was read from.
	return strings.Clone(s.cutName(name, id)), nil
}

// cutName bounds a folder's name, which a path repeats for every folder under
// it.
func (s *Store) cutName(name string, id ndb.NID) string {
	most := s.limits.MaxFolderName
	if len(name) <= most {
		return name
	}
	for most > 0 && !utf8.RuneStart(name[most]) {
		most--
	}
	s.log.add(defect(DefectLimitReached), id, 0)
	return strings.Clone(name[:most])
}
