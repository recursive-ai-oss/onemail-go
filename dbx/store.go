package dbx

import (
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"
	"path"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// foldersFile is the folder list of a store.
const foldersFile = "Folders.dbx"

// maxPathDepth bounds the parents joined into a folder's path.
const maxPathDepth = 64

// FolderRecord is a record of Folders.dbx.
type FolderRecord struct {
	// Index is the folder's number.
	Index int
	// ParentIndex is the number of the folder holding this one, -1 for a
	// top-level record such as "Outlook Express" or an account.
	ParentIndex int
	// Position is the record's place in the index, from 0.
	Position int
	Name     string
	// FileName is the folder's message file, "" when it has none.
	FileName string
	Flags    uint32
	// Messages and Unread are the counts the record states, and Special the
	// kind of a standard folder (1 Inbox, 2 Outbox, 3 Sent Items, 4 Deleted
	// Items, 5 Drafts, not confirmed by the format notes). Each is -1 when
	// absent.
	Messages, Unread, Special int
	// Record holds every field, including those not named above.
	Record *Record
}

func folderRecord(r *Record, position int) *FolderRecord {
	return &FolderRecord{
		Index:       r.number(0x00, 0),
		ParentIndex: r.number(0x01, -1),
		Position:    position,
		Name:        r.text(0x02),
		FileName:    r.text(0x03),
		Flags:       uint32(r.number(0x06, 0)),
		Messages:    r.number(0x07, -1),
		Unread:      r.number(0x08, -1),
		Special:     r.number(0x09, -1),
		Record:      r,
	}
}

// Folder is a folder of a [Store].
type Folder struct {
	// FolderRecord is the folder's record in Folders.dbx. For a file the folder
	// list does not name, Name and FileName come from the file, Index,
	// ParentIndex, Position and the counts are -1 and Record is nil.
	FolderRecord
	// Path is the folder names from the top down, each as stored, without the
	// top-level records; nil for a top-level record. Two accounts holding
	// folders of the same name give the same path.
	Path []string

	store  *Store
	parent *Folder
	file   string // the message file as the directory names it, "" if absent
}

// Parent returns the folder holding this one. It is nil for a folder directly
// below a top-level record, for a top-level record itself, and where the parent
// is missing or the chain of parents loops.
func (f *Folder) Parent() *Folder { return f.parent }

// File returns the name of the folder's message file in the store directory,
// "" when the folder has none, it is missing, or an earlier folder names it. A
// file is listed once, so that a damaged folder list cannot multiply the work.
func (f *Folder) File() string { return f.file }

// Unlisted reports a message file that Folders.dbx does not name.
func (f *Folder) Unlisted() bool { return f.Record == nil }

// Messages lists the folder's messages in index order. A folder without a
// message file has none; a file that is not an Outlook Express file has none
// either. An error is an I/O failure and ends the sequence.
func (f *Folder) Messages() iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		if f.file == "" {
			return
		}
		s := f.store
		src, closer, err := s.open(f.file)
		if err != nil {
			yield(nil, err)
			return
		}
		defer closer.Close()
		file, err := newFile(*src)
		if errors.Is(err, ErrFormat) {
			return
		}
		if err != nil {
			yield(nil, err)
			return
		}
		if file.kind != KindMessages {
			return
		}
		name := f.file
		err = listMessages(&file.src, func(m *Message) bool {
			m.Folder = f.Path
			m.open = func() (*source, io.Closer, error) { return s.open(name) }
			return yield(m, nil)
		})
		if err != nil {
			yield(nil, err)
		}
	}
}

// Store is an Outlook Express store directory. It holds no open file, so there
// is nothing to close, and it is safe for concurrent use if its file system is.
type Store struct {
	fsys    fs.FS
	limits  Limits
	log     *defectLog
	folders []*Folder
}

// OpenStore reads the store in the named directory.
func OpenStore(dir string, opts ...Option) (*Store, error) {
	return NewStore(os.DirFS(dir), opts...)
}

// NewStore reads the store whose files are at the top of fsys. It reads
// Folders.dbx; message files are read as their folders are listed. The files of
// fsys must implement io.ReaderAt or io.Seeker.
//
// Message files the folder list does not name, all of them when Folders.dbx is
// missing or unreadable, are listed after it as folders of their own, by file
// name. NewStore returns [ErrFormat] when there is neither a folder list nor a
// message file.
func NewStore(fsys fs.FS, opts ...Option) (*Store, error) {
	limits := newConfig(opts).limits
	s := &Store{fsys: fsys, limits: limits, log: &defectLog{max: limits.MaxDefects}}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var names []string // the .dbx files, sorted as ReadDir sorts
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(path.Ext(e.Name()), ".dbx") {
			names = append(names, e.Name())
		}
	}
	listed, err := s.readFolders(names)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if listed[name] {
			continue
		}
		kind, err := s.kindOf(name)
		if err != nil {
			return nil, err
		}
		if kind != KindMessages {
			continue
		}
		stem := name[:len(name)-len(".dbx")]
		s.log.add(item.Defect{Family: Family, Code: DefectUnlistedFile, Offset: -1, File: name})
		s.folders = append(s.folders, &Folder{
			FolderRecord: FolderRecord{Index: -1, ParentIndex: -1, Position: -1, Name: stem, FileName: name,
				Messages: -1, Unread: -1, Special: -1},
			Path:  []string{stem},
			store: s,
			file:  name,
		})
	}
	if len(s.folders) == 0 && !slices.ContainsFunc(names, isFoldersFile) {
		return nil, ErrFormat
	}
	return s, nil
}

func isFoldersFile(name string) bool { return strings.EqualFold(name, foldersFile) }

// readFolders builds the folders from Folders.dbx and returns the files they
// name, with the folder list itself.
func (s *Store) readFolders(names []string) (map[string]bool, error) {
	listed := map[string]bool{}
	i := slices.IndexFunc(names, isFoldersFile)
	if i < 0 {
		return listed, nil
	}
	listed[names[i]] = true
	src, closer, err := s.open(names[i])
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	file, err := newFile(*src)
	if errors.Is(err, ErrFormat) {
		return listed, nil
	}
	if err != nil {
		return nil, err
	}

	// Looked up by lower-cased name, since Outlook Express ran on a file system
	// that ignores case.
	byName := make(map[string]string, len(names))
	for _, n := range names {
		if key := strings.ToLower(n); byName[key] == "" {
			byName[key] = n
		}
	}
	byIndex := map[int]*Folder{}
	for r, err := range file.Folders() {
		if err != nil {
			return nil, err
		}
		if len(s.folders) >= s.limits.MaxFolders {
			s.log.add(src.defect(DefectFolderLimit, r.Record.Offset))
			break
		}
		f := &Folder{FolderRecord: *r, store: s}
		if r.FileName != "" {
			if name := byName[strings.ToLower(r.FileName)]; name != "" && !listed[name] {
				f.file = name
				listed[name] = true
			}
		}
		s.folders = append(s.folders, f)
		if _, ok := byIndex[f.Index]; !ok {
			byIndex[f.Index] = f
		}
	}
	link(s.folders, byIndex)
	return listed, nil
}

// link sets each folder's parent and path.
func link(folders []*Folder, byIndex map[int]*Folder) {
	// looped marks folders whose chain of parents comes back on itself. Each
	// folder is walked once: 1 while on the current walk, 2 when done.
	state := make(map[*Folder]uint8, len(folders))
	looped := map[*Folder]bool{}
	var walk []*Folder
	for _, f := range folders {
		walk = walk[:0]
		p := f
		for p != nil && state[p] == 0 {
			state[p] = 1
			walk = append(walk, p)
			if p.ParentIndex == -1 {
				break
			}
			p = byIndex[p.ParentIndex]
		}
		if p != nil && state[p] == 1 && p.ParentIndex != -1 {
			// p is on this walk, so everything from p on is the loop.
			for _, q := range walk[slices.Index(walk, p):] {
				looped[q] = true
			}
		}
		for _, q := range walk {
			state[q] = 2
		}
	}
	for _, f := range folders {
		if f.ParentIndex == -1 {
			continue
		}
		if p := byIndex[f.ParentIndex]; p != nil && p.ParentIndex != -1 && !looped[f] {
			f.parent = p
		}
	}
	for _, f := range folders {
		if f.ParentIndex == -1 {
			continue
		}
		var names []string
		for p := f; p != nil && p.ParentIndex != -1 && len(names) < maxPathDepth; p = p.parent {
			names = append(names, p.Name)
		}
		slices.Reverse(names)
		f.Path = names
	}
}

func (s *Store) open(name string) (*source, io.Closer, error) {
	r, size, closer, err := openFS(s.fsys, name)
	if err != nil {
		return nil, nil, err
	}
	return &source{r: r, size: size, limits: s.limits, log: s.log, name: name}, closer, nil
}

func (s *Store) kindOf(name string) (Kind, error) {
	src, closer, err := s.open(name)
	if err != nil {
		return KindUnknown, err
	}
	defer closer.Close()
	var head [8]byte
	n := min(max(src.size, 0), int64(len(head)))
	if err := src.read(head[:n], 0); err != nil {
		return KindUnknown, err
	}
	return Detect(head[:n]), nil
}

// Folders returns every folder: the records of Folders.dbx in index order,
// top-level records included, then the unlisted files. The caller must not
// modify the slice.
func (s *Store) Folders() []*Folder { return s.folders }

// Messages lists the messages of every folder, folder by folder.
func (s *Store) Messages() iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		for _, f := range s.folders {
			for m, err := range f.Messages() {
				if !yield(m, err) || err != nil {
					return
				}
			}
		}
	}
}

// Defects returns what has been found wrong so far in any file of the store:
// each defect of each file once, in the order first found. Offsets are positions
// in the file the defect names.
func (s *Store) Defects() []item.Defect { return s.log.defects() }
