package maildir

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"iter"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/internal/defectlog"
	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of everything this package reports.
const Family item.Family = "maildir"

// The defects. A defect's File is the path of the file concerned. A list cut at
// Limits.MaxDefects ends with [item.DefectLimitExceeded].
const (
	// DefectUnrecognisedFileName: a name's info part is not of the standard
	// form "2,flags". It is kept and not interpreted.
	DefectUnrecognisedFileName item.Code = "unrecognised-file-name"
	// DefectUnsortedFlags: flags are repeated or not in ASCII order.
	DefectUnsortedFlags item.Code = "unsorted-flags"
	// DefectUnknownKeywordLetter: a keyword letter has no name. The letter
	// stands as the keyword.
	DefectUnknownKeywordLetter item.Code = "unknown-keyword-letter"
	// DefectMalformedControlFile: a keyword or UID file, or a line of it,
	// cannot be read, or the file is over Limits.MaxControlFileBytes.
	DefectMalformedControlFile item.Code = "malformed-control-file"
)

// The control files of a folder.
const (
	folderMarker    = "maildirfolder"
	dovecotKeywords = "dovecot-keywords"
	dovecotUIDList  = "dovecot-uidlist"
	courierDir      = "courierimapkeywords"
	courierKeywords = courierDir + "/:list"
)

// Store is a mailbox. It holds no open file, so there is nothing to close. It is
// safe for concurrent use if its file system is.
type Store struct {
	fsys fs.FS
	c    config
	log  defectlog.Log

	mu      sync.Mutex // guards folders and the keyword files
	folders []*Folder

	// moved holds, by folder directory, where each unique name was last found,
	// for messages that another program has renamed.
	movedMu sync.Mutex
	moved   map[string]map[string]string
}

// OpenStore reads the mailbox in the named directory.
func OpenStore(dir string, opts ...Option) (*Store, error) {
	return NewStore(Dir(dir), opts...)
}

// NewStore reads the mailbox at the top of fsys, which must implement [FS] for
// anything to be written. A directory that is no mailbox, an empty one
// included, has no folders; [Store.CreateFolder] makes it one. See [Detect].
func NewStore(fsys fs.FS, opts ...Option) (*Store, error) {
	s := &Store{fsys: fsys, c: newConfig(opts)}
	s.log = defectlog.Log{Max: s.c.limits.MaxDefects, Family: Family}
	names, err := folderNames(fsys)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		s.folders = append(s.folders, s.newFolder(name))
	}
	return s, nil
}

func isDir(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && info.IsDir()
}

// folderNames lists the inbox, if the top holds cur or new, then the Maildir++
// folders by name. Folders do not nest on disk.
func folderNames(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var names []string
	if isDir(fsys, "cur") || isDir(fsys, "new") {
		names = append(names, "")
	}
	for _, e := range entries {
		name, dotted := strings.CutPrefix(e.Name(), ".")
		if dotted && name != "" && isDir(fsys, e.Name()) &&
			(isDir(fsys, e.Name()+"/cur") || isDir(fsys, e.Name()+"/new")) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// Kind says what a directory is.
type Kind uint8

// The kinds.
const (
	// KindNone: no Maildir.
	KindNone Kind = iota
	// KindFolder: a single Maildir folder, with cur and new.
	KindFolder
	// KindRoot: a Maildir++ mailbox, a folder that holds others.
	KindRoot
)

// Detect says what is at the top of fsys.
func Detect(fsys fs.FS) (Kind, error) {
	if !isDir(fsys, "cur") || !isDir(fsys, "new") {
		return KindNone, nil
	}
	names, err := folderNames(fsys)
	if err != nil || len(names) < 2 {
		return KindFolder, err
	}
	return KindRoot, nil
}

// Folder is the inbox or a Maildir++ folder of a [Store].
type Folder struct {
	// Name is the folder's name without the leading dot, "" for the inbox.
	Name string
	// Path is the name as a list, as other stores give it: nil for the inbox.
	// A Maildir++ name such as "Archive.2024" stays one name.
	Path []string

	store *Store
}

func (s *Store) newFolder(name string) *Folder {
	f := &Folder{Name: name, store: s}
	if name != "" {
		f.Path = []string{name}
	}
	return f
}

// dir is the folder's directory.
func (f *Folder) dir() string {
	if f.Name == "" {
		return "."
	}
	return "." + f.Name
}

// Folders returns the inbox and then the folders by name.
func (s *Store) Folders() []*Folder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.folders)
}

// Folder returns the folder of that name, "" for the inbox.
func (s *Store) Folder(name string) (*Folder, bool) {
	for _, f := range s.Folders() {
		if f.Name == name {
			return f, true
		}
	}
	return nil, false
}

// Messages lists the messages of every folder, folder by folder.
func (s *Store) Messages() iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		for _, f := range s.Folders() {
			for m, err := range f.Messages() {
				if !yield(m, err) || err != nil {
					return
				}
			}
		}
	}
}

// Defects returns what listing has found wrong so far, each defect once.
func (s *Store) Defects() []item.Defect { return s.log.List() }

// Message is one message file. It is [item.Content]: the file's bytes. Another
// program may rename the file at any time, as a mail client does to set flags:
// it is then found by its unique name in cur and new, and what the Message
// says of it stays as listed. Once it is gone, reading it gives an error
// matching fs.ErrNotExist.
type Message struct {
	// Name is the file name taken apart.
	Name Name
	// Folder is the folder's Path, FolderName its name.
	Folder     []string
	FolderName string
	// Subdirectory is "cur" or "new".
	Subdirectory string
	// FileName is the name of the file, Path its path in the mailbox.
	FileName, Path string
	// Position is the message's place in its folder's listing, from 0.
	Position int
	// Flags are the name's, with item.FlagRecent for a file in new.
	Flags item.Flags
	// Keywords are the names of the message's keywords.
	Keywords []string
	// UID is the identifier dovecot-uidlist gives the message, 0 for none.
	UID uint32
	// Modified is the file's modification time, which mail servers take as the
	// delivery date.
	Modified time.Time

	Defects []item.Defect

	size  int64
	store *Store
}

var _ item.Content = (*Message)(nil)

// Open returns a reader of the message.
func (m *Message) Open() (io.ReadCloser, error) {
	f, _, err := m.store.open(m.Path)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Size returns the size of the file when it was listed.
func (m *Message) Size() (int64, error) { return m.size, nil }

// Raw returns the whole message.
func (m *Message) Raw() ([]byte, error) {
	data, err := fs.ReadFile(m.store.fsys, m.Path)
	if errors.Is(err, fs.ErrNotExist) {
		if p, ok := m.store.current(m.Path); ok {
			return fs.ReadFile(m.store.fsys, p)
		}
	}
	return data, err
}

// open opens the message file listed as name, wherever it is now.
func (s *Store) open(name string) (fs.File, string, error) {
	f, err := s.fsys.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		if p, ok := s.current(name); ok {
			f, err = s.fsys.Open(p)
			return f, p, err
		}
	}
	return f, name, err
}

// current returns the path of the file that has the unique name of the one at
// name, which is no longer there. A folder is read again only when what is
// known of it does not answer, so that renaming many messages costs one
// reading and not one each.
func (s *Store) current(name string) (string, bool) {
	dir := path.Dir(path.Dir(name))
	unique := ParseName(path.Base(name)).Unique
	s.movedMu.Lock()
	defer s.movedMu.Unlock()
	if p, ok := s.moved[dir][unique]; ok && p != name {
		if _, err := fs.Stat(s.fsys, p); err == nil {
			return p, true
		}
	}
	found := map[string]string{}
	for _, sub := range []string{"new", "cur"} {
		// A directory that cannot be read holds nothing that can be found.
		entries, _ := fs.ReadDir(s.fsys, path.Join(dir, sub))
		for _, e := range entries {
			if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				found[ParseName(e.Name()).Unique] = path.Join(dir, sub, e.Name())
			}
		}
	}
	if s.moved == nil {
		s.moved = map[string]map[string]string{}
	}
	s.moved[dir] = found
	p, ok := found[unique]
	return p, ok && p != name
}

// Item parses the message. Its provenance names the folder, its delivery date
// is the file's modification time, and its defects include the file name's.
// opts are passed to [eml.Parse].
func (m *Message) Item(opts ...eml.Option) (*eml.Message, error) {
	data, err := m.Raw()
	if err != nil {
		return nil, err
	}
	all := []eml.Option{
		eml.WithProvenance(item.Provenance{Format: item.FormatMaildir, Folder: slices.Clone(m.Folder),
			Offset: 0, Length: int64(len(data)), Index: int64(m.Position)}),
		eml.WithDefects(m.Defects...),
	}
	if !m.Modified.IsZero() {
		all = append(all, eml.WithDate(item.DateDelivery, item.Date{Time: m.Modified.UTC(), ZoneKnown: true}))
	}
	return eml.Parse(data, append(all, opts...)...)
}

// Messages lists the folder's messages: cur, then new, each by file name. Names
// that start with "." are skipped, and tmp is never listed. A message that
// another program renames while the folder is listed is given under its new
// name. An error is an I/O failure and ends the sequence. A keyword or UID file
// that cannot be read is a defect.
func (f *Folder) Messages() iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		s := f.store
		control, err := s.readControl(f.dir(), true)
		if err != nil {
			yield(nil, err)
			return
		}
		// new is read before cur: a message moves from the first to the second,
		// and so is seen in one of them.
		subs := [2]string{"cur", "new"}
		var entries [2][]fs.DirEntry
		for i := 1; i >= 0; i-- {
			entries[i], err = fs.ReadDir(s.fsys, path.Join(f.dir(), subs[i]))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				yield(nil, err)
				return
			}
		}
		// The files that have been given, or will be under the name they were
		// read with: a renamed one is not given twice.
		listed := map[string]bool{}
		for i, sub := range subs {
			for _, e := range entries[i] {
				listed[path.Join(f.dir(), sub, e.Name())] = true
			}
		}
		position := 0
		for i, sub := range subs {
			for _, e := range entries[i] {
				if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
					continue
				}
				at := sub
				info, err := e.Info()
				if errors.Is(err, fs.ErrNotExist) {
					p, ok := s.current(path.Join(f.dir(), sub, e.Name()))
					if !ok || listed[p] {
						continue // removed, or given under the new name
					}
					listed[p] = true
					at = path.Base(path.Dir(p))
					if info, err = fs.Stat(s.fsys, p); errors.Is(err, fs.ErrNotExist) {
						continue
					}
				}
				if err != nil {
					yield(nil, err)
					return
				}
				m := s.message(f, at, info, control)
				m.Position = position
				position++
				if !yield(m, nil) {
					return
				}
			}
		}
	}
}

func (s *Store) message(f *Folder, sub string, info fs.FileInfo, control *control) *Message {
	name := info.Name()
	m := &Message{
		Name: ParseName(name), Folder: f.Path, FolderName: f.Name, Subdirectory: sub,
		FileName: name, Path: path.Join(f.dir(), sub, name),
		Modified: info.ModTime(), size: info.Size(), store: s,
	}
	m.Flags = m.Name.Flags
	if sub == "new" {
		m.Flags |= item.FlagRecent
	}
	for i := range m.Name.Defects {
		m.Name.Defects[i].File = m.Path
	}
	m.Defects = slices.Clone(m.Name.Defects)
	unknown := false
	for _, c := range []byte(m.Name.KeywordLetters) {
		keyword := control.letters[c-'a']
		if keyword == "" {
			keyword, unknown = string(rune(c)), true
		}
		m.Keywords = append(m.Keywords, keyword)
	}
	if unknown {
		m.Defects = append(m.Defects, item.Defect{Family: Family, Code: DefectUnknownKeywordLetter, Offset: -1, File: m.Path})
	}
	for _, i := range control.courier[m.Name.Unique] {
		if k := control.courierNames[i]; !slices.Contains(m.Keywords, k) {
			m.Keywords = append(m.Keywords, k)
		}
	}
	m.UID = control.uids[m.Name.Unique]
	for _, d := range m.Defects {
		s.log.Add(d)
	}
	return m
}

// control is what a folder's control files say.
type control struct {
	letters      [26]string
	courierNames []string
	courier      map[string][]int // unique name to indexes into courierNames
	uids         map[string]uint32
}

// readFile reads a control file of a folder: nil when there is none, or it is
// too large.
func (s *Store) readFile(name string) ([]byte, error) {
	f, err := s.fsys.Open(name)
	// Windows calls a name with a colon invalid, such as Courier's list, so no
	// file has it there.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	limit := s.c.limits.MaxControlFileBytes
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		s.malformed(name, -1)
		return nil, nil
	}
	return data, nil
}

func (s *Store) malformed(name string, offset int) {
	s.log.Add(item.Defect{Family: Family, Code: DefectMalformedControlFile, Offset: int64(offset), File: name})
}

// lines calls f with each line of data, without its ending, and its offset.
func lines(data []byte, f func(line string, offset int)) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, len(data)+1)
	for offset := 0; sc.Scan(); {
		f(sc.Text(), offset)
		i := bytes.IndexByte(data[offset:], '\n')
		offset += i + 1
	}
}

// keywordLine reads a line of dovecot-keywords: "<index> <name>".
func keywordLine(line string) (index int, name string, ok bool) {
	number, name, ok := strings.Cut(line, " ")
	index, err := strconv.Atoi(number)
	return index, name, ok && err == nil && index >= 0 && index < 26 && name != ""
}

// readControl reads the control files of a folder; without all, only the
// keyword names, which is what a message just delivered can have.
func (s *Store) readControl(dir string, all bool) (*control, error) {
	c := &control{}
	read := func(file string) (string, []byte, error) {
		name := path.Join(dir, file)
		data, err := s.readFile(name)
		// A control file that cannot be read costs what it holds, not the
		// messages beside it.
		if err != nil {
			s.malformed(name, -1)
		}
		return name, data, nil
	}
	name, data, err := read(dovecotKeywords)
	if err != nil {
		return nil, err
	}
	lines(data, func(line string, offset int) {
		if i, keyword, ok := keywordLine(line); ok {
			c.letters[i] = keyword
		} else if line != "" {
			s.malformed(name, offset)
		}
	})
	if !all {
		return c, nil
	}

	// Courier's list: the keyword names, an empty line, then
	// "unique:index index" with positions in the list.
	if name, data, err = read(courierKeywords); err != nil {
		return nil, err
	}
	named := false
	lines(data, func(line string, offset int) {
		switch {
		case !named && line == "":
			named = true
		case !named:
			c.courierNames = append(c.courierNames, line)
		case line != "":
			unique, positions, ok := strings.Cut(line, ":")
			for _, p := range strings.Fields(positions) {
				i, err := strconv.Atoi(p)
				if err != nil || i < 0 || i >= len(c.courierNames) {
					ok = false
					continue
				}
				if c.courier == nil {
					c.courier = map[string][]int{}
				}
				if !slices.Contains(c.courier[unique], i) && len(c.courier[unique]) < 1000 {
					c.courier[unique] = append(c.courier[unique], i)
				}
			}
			if !ok {
				s.malformed(name, offset)
			}
		}
	})

	// Dovecot's UID list: a header line, then "uid [fields] :file name".
	if name, data, err = read(dovecotUIDList); err != nil {
		return nil, err
	}
	lines(data, func(line string, offset int) {
		if offset == 0 || line == "" {
			return
		}
		fields, file, ok := strings.Cut(line, " :")
		number, _, _ := strings.Cut(fields, " ")
		uid, err := strconv.ParseUint(number, 10, 32)
		if !ok || err != nil {
			s.malformed(name, offset)
			return
		}
		if c.uids == nil {
			c.uids = map[string]uint32{}
		}
		c.uids[ParseName(file).Unique] = uint32(uid)
	})
	return c, nil
}
