package pst

import (
	"io"
	"iter"
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/internal/filelock"
	"recursiveai.org/go/onemail/pst/ndb"
)

// ErrFormat is returned for input that has no usable PST or OST header.
var ErrFormat = ndb.ErrFormat

// Store is an open PST or OST file.
type Store struct {
	f      *ndb.File
	limits Limits
	log    defectLog
	closer io.Closer

	props   mapi.Object
	names   map[mapi.ID]mapi.PropertyName
	folders []*Folder
	byID    map[ndb.NID]*Folder
	// folderBudget is the memory left for the properties of folders.
	folderBudget budget
	// walk is what is left for all messages together.
	walk *walk
	// holes, when not nil, watches the values of an item being recovered.
	holes *holes
	// recovery, when not nil, goes into the provenance of the messages read.
	recovery *item.Recovery
}

// Open opens the named store for reading. Close it when done.
func Open(name string, opts ...Option) (*Store, error) {
	file, err := filelock.OpenReader(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	s, err := NewFile(file, info.Size(), opts...)
	if err != nil {
		file.Close()
		return nil, err
	}
	s.closer = file
	return s, nil
}

// NewFile reads a store of size bytes from r: its properties, its named
// properties and its folder tree. It returns [ErrFormat] when there is no
// usable header. A damaged store opens with what can be read, down to no
// folders at all.
//
// The password of a store is not asked for: it does not protect the contents.
func NewFile(r io.ReaderAt, size int64, opts ...Option) (*Store, error) {
	limits := newLimits(opts)
	f, err := ndb.NewFile(r, size, ndb.WithLimits(limits.Database))
	if err != nil {
		return nil, err
	}
	return newStore(f, limits)
}

// newStore reads a store from its node database.
func newStore(f *ndb.File, limits Limits) (*Store, error) {
	s := &Store{f: f, limits: limits, log: defectLog{max: limits.MaxDefects},
		folderBudget: budget{limits.MaxFolderBytes},
		walk:         newWalk(limits, f.Size(), f.Header().Layout == ndb.Unicode4K)}
	if err := s.readNames(); err != nil {
		return nil, err
	}
	if err := s.readProperties(); err != nil {
		return nil, err
	}
	if err := s.readFolders(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) readProperties() error {
	r, err := s.node(ndb.NIDMessageStore)
	if r == nil || err != nil {
		return err
	}
	pc, err := r.context()
	if pc == nil || err != nil {
		return err
	}
	defer r.done()
	props, err := r.properties(pc)
	s.props.Props = mapi.NewBag(props...)
	return err
}

// node reads the heap of a node. It returns nil, with a defect, when there is
// no such node.
func (s *Store) node(id ndb.NID) (*reading, error) {
	n, ok, err := s.f.Node(id)
	if err != nil {
		return nil, err
	}
	if !ok {
		s.log.add(defect(DefectNodeNotFound), id, 0)
		return nil, nil
	}
	return s.open(n.Data, n.Sub, id, 0)
}

// Close closes the file if [Open] opened it. Messages of the store can be read
// only until then.
func (s *Store) Close() error {
	if s.closer == nil {
		return nil
	}
	return s.closer.Close()
}

// Database returns the node database under the store.
func (s *Store) Database() *ndb.File { return s.f }

// Format returns [item.FormatOST] for an offline folders file and otherwise
// [item.FormatPST].
func (s *Store) Format() item.Format {
	if s.f.Header().ClientMagic == ndb.MagicOST {
		return item.FormatOST
	}
	return item.FormatPST
}

// Properties returns the properties of the store itself.
func (s *Store) Properties() *mapi.Object { return &s.props }

// DisplayName returns the store's name, or "".
func (s *Store) DisplayName() string {
	name, _ := s.props.String(mapi.PidTagDisplayName)
	return name
}

// pidTagPstPassword holds the CRC of the store's password (MS-PST section
// 2.4.3.3).
const pidTagPstPassword mapi.ID = 0x67ff

// PasswordCRC returns the checksum a password-protected store keeps of its
// password, as [ndb.CRC] computes it. ok is false for a store without one. It
// protects nothing: the contents are read without it.
func (s *Store) PasswordCRC() (crc uint32, ok bool) {
	v, ok := s.props.Int32(pidTagPstPassword)
	return uint32(v), ok && v != 0
}

// Root returns the root folder, which holds every other. It is nil when the
// root folder is missing.
func (s *Store) Root() *Folder {
	if len(s.folders) == 0 {
		return nil
	}
	return s.folders[0]
}

// Folders lists every folder, search folders included, each before those it
// holds, in the order the store lists them. The root folder comes first.
func (s *Store) Folders() []*Folder { return slices.Clone(s.folders) }

// Folder returns the folder with the node identifier.
func (s *Store) Folder(id ndb.NID) (*Folder, bool) {
	f, ok := s.byID[id]
	return f, ok
}

// Messages lists the ordinary messages of every folder, folder by folder in
// the order of [Store.Folders]. Search folders only point at messages of other
// folders and are passed over, and so are associated messages. A message that
// several folders of a damaged store list comes once. An error is an I/O
// failure and ends the sequence.
func (s *Store) Messages() iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		seen := map[ndb.NID]bool{}
		for _, f := range s.folders {
			if f.Search {
				continue
			}
			for m, err := range f.list(ndb.NIDTypeContentsTable, seen) {
				if !yield(m, err) || err != nil {
					return
				}
			}
		}
	}
}

// Message reads the message, ordinary or associated, with the node identifier.
// ok is false when the store has no readable message there.
func (s *Store) Message(id ndb.NID) (m *Message, ok bool, err error) {
	if t := id.Type(); t != ndb.NIDTypeNormalMessage && t != ndb.NIDTypeAssocMessage {
		return nil, false, nil
	}
	n, ok, err := s.f.Node(id)
	if !ok || err != nil {
		return nil, false, err
	}
	m, err = s.message(n, s.byID[n.Parent], -1, nil)
	return m, m != nil, err
}

// Defects returns what has been found wrong so far, in the node database and
// above it. Reading is lazy, so the list grows as the store is read.
func (s *Store) Defects() []item.Defect {
	list, _ := s.log.report()
	return append(s.f.Defects(), list...)
}

// DroppedDefects returns the number of defects beyond Limits.MaxDefects.
func (s *Store) DroppedDefects() int {
	_, n := s.log.report()
	return n
}
