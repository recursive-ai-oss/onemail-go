package olm

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"math"
	"os"
	"slices"
	"strings"
	"sync"

	"recursiveai.org/go/onearchive/zip"
	"recursiveai.org/go/onemail/item"
)

const (
	localDir       = "Local/"
	messagesDir    = "com.microsoft.__Messages"
	attachmentsDir = "com.microsoft.__Attachments"
)

// kindDirs are the trees under Local/ that hold the other kinds of record.
var kindDirs = []string{"Calendar", "Address Book", "Tasks", "Notes"}

// directoryRecord is the fixed part of a central directory record (APPNOTE
// 4.3.12).
const directoryRecord = 46

// Archive is an open archive. It is safe for concurrent use if its io.ReaderAt
// is, as *os.File and *bytes.Reader are.
type Archive struct {
	size   int64
	cfg    config
	zip    *zip.Reader
	src    *source
	file   io.Closer
	name   string
	log    *defectLog
	folder map[folderKey]*Folder
	// folders is sorted by path, a tree of another kind before the mail tree.
	folders     []*Folder
	attachments int

	// checked remembers the attachment entries recovery has read through.
	checked sync.Map
	// short holds the names of the entries found to be cut or damaged.
	short sync.Map

	indexOnce sync.Once
	indexErr  error
	index     map[string]*zip.Entry

	recordsOnce sync.Once
	recordsErr  error
	records     map[folderKey][]located

	damage damageLog
}

// source remembers the first I/O failure of the file, to tell it from damage.
type source struct {
	r   io.ReaderAt
	mu  sync.Mutex
	err error
}

func (s *source) ReadAt(p []byte, off int64) (int, error) {
	n, err := s.r.ReadAt(p, off)
	if err != nil && err != io.EOF {
		s.mu.Lock()
		if s.err == nil {
			s.err = err
		}
		s.mu.Unlock()
	}
	return n, err
}

func (s *source) failure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

type folderKey struct {
	path string
	mail bool
}

// Folder is a folder of an archive: a mail folder, or the folder holding one of
// the other kinds of record.
type Folder struct {
	// Name is the last name of the path.
	Name string
	// Path is the folder names from the top down.
	Path []string
	// Mail is true in the tree of mail folders.
	Mail bool

	path    string // Path joined with "/"
	archive *Archive
	parent  *Folder
}

// Parent returns the folder holding this one, nil at the top.
func (f *Folder) Parent() *Folder { return f.parent }

// Items lists the records filed in the folder, not those of its subfolders, in
// the order of the zip directory. The first call on an archive indexes the
// record files of every folder.
func (f *Folder) Messages() iter.Seq2[*Item, error] {
	return func(yield func(*Item, error) bool) {
		a := f.archive
		a.recordsOnce.Do(a.indexRecords)
		if a.recordsErr != nil {
			yield(nil, a.recordsErr)
			return
		}
		key := folderKey{f.path, f.Mail}
		var index int64
		for _, r := range a.records[key] {
			if !a.readEntry(r, &index, yield) {
				return
			}
		}
	}
}

// Open opens the named archive. Close it when done; items listed from it can be
// read only until then.
func Open(name string, opts ...Option) (*Archive, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		var a *Archive
		if a, err = NewFile(f, info.Size(), opts...); err == nil {
			a.file, a.name = f, name
			return a, nil
		}
	}
	f.Close()
	return nil, err
}

// NewFile reads an archive of size bytes from r. It reads the zip directory
// once, to find the folders, and no record.
//
// It returns [ErrFormat] when r is not a zip file whose directory can be read,
// or holds neither anything under Local/ nor a category list. With
// [WithRecovery], a file with nothing to recover opens as an empty archive
// whose [Archive.Damage] says so.
func NewFile(r io.ReaderAt, size int64, opts ...Option) (*Archive, error) {
	a := &Archive{cfg: newConfig(opts), src: &source{r: r}, size: size, folder: map[folderKey]*Folder{}}
	a.log = &defectLog{max: a.cfg.limits.MaxDefects}
	a.damage.max = a.cfg.limits.MaxDefects
	var err error
	nothing := false
	a.zip, err = openZip(a.src, size, &a.cfg)
	// A search cut short gives what it found, with the limit error. The damage
	// it lists says that it was cut.
	if a.zip != nil && errors.Is(err, zip.ErrLimit) && a.src.failure() == nil {
		err = nil
	}
	if err != nil {
		if failed := a.src.failure(); failed != nil {
			return nil, failed
		}
		if !a.cfg.recovery || !errors.Is(err, zip.ErrFormat) {
			return nil, fmt.Errorf("%w: %w", ErrFormat, err)
		}
		// No entry was found: go on with an archive that holds none.
		if a.zip, err = zip.OpenBytes(emptyZip); err != nil {
			return nil, err
		}
		nothing = true
		a.damage.add(Damage{Kind: DirectoryUnusable, Length: size})
		a.log.add(DefectArchiveRecovered, "")
	}
	found := false
	err = a.walk(func(e *zip.Entry) {
		found = found || strings.HasPrefix(e.Name, localDir) || e.Name == "Categories.xml"
	}, func(l located) bool {
		a.scan(l.entry)
		return true
	})
	if err != nil {
		return nil, err
	}
	if !found && !nothing && !(a.cfg.recovery && len(a.zip.Damage()) > 0) {
		return nil, ErrFormat
	}
	slices.SortFunc(a.folders, func(x, y *Folder) int {
		if c := strings.Compare(x.path, y.path); c != 0 {
			return c
		}
		switch {
		case x.Mail == y.Mail:
			return 0
		case y.Mail:
			return -1
		}
		return 1
	})
	a.noteDamage()
	return a, nil
}

// emptyZip is an end of central directory record alone (APPNOTE 4.3.16).
var emptyZip = append([]byte("PK\x05\x06"), make([]byte, 18)...)

// openZip opens the zip with its own entry limits off: this package applies
// them itself, so that what is within a limit is still read.
func openZip(r io.ReaderAt, size int64, cfg *config) (*zip.Reader, error) {
	opts := []zip.ReaderOption{
		zip.WithLazyDirectory(),
		zip.WithLimits(zip.Limits{
			// Outlook compresses with Deflate, so a large Zstandard window is only a
			// way to use memory.
			MaxWindowSize: 8 << 20,
			// A PPMd or LZMA entry states the size of its model. Readers that
			// are open together each hold one.
			MaxMemory:  cfg.limits.MaxDecoderBytes,
			MaxEntries: zip.Unlimited, MaxEntrySize: zip.Unlimited, MaxTotalSize: zip.Unlimited,
			MaxExpansionRatio: cfg.limits.MaxExpansionRatio,
			MaxNameLength:     math.MaxUint16, MaxNameDepth: zip.Unlimited,
		}),
	}
	if cfg.noChecksum {
		opts = append(opts, zip.WithoutChecksum())
	}
	if cfg.recovery {
		opts = append(opts, zip.WithRecovery(), zip.WithMaxRecoveryBytes(cfg.limits.MaxRecoveryBytes))
	}
	return zip.NewReader(r, size, opts...)
}

// Detect reports whether r holds an Outlook for Mac archive: a zip file with an
// entry in one of the trees of records under Local/.
func Detect(r io.ReaderAt, size int64) bool {
	cfg := newConfig(nil)
	z, err := openZip(r, size, &cfg)
	if err != nil {
		return false
	}
	for e, err := range z.Entries() {
		if err != nil {
			return false
		}
		rest, ok := strings.CutPrefix(e.Name, localDir)
		if !ok {
			continue
		}
		first, _, more := strings.Cut(rest, "/")
		if more && (first == messagesDir || slices.Contains(kindDirs, first)) {
			return true
		}
	}
	return false
}

// Close closes the file if Open opened it. An attachment read afterwards
// gives an error matching [io/fs.ErrClosed], as does listing more items.
func (a *Archive) Close() error {
	if a.file != nil {
		return a.file.Close()
	}
	return nil
}

// Name returns the name given to Open, "" for an archive opened with NewFile.
func (a *Archive) Name() string { return a.name }

// Folders returns every folder, those without any record included, in the order
// of their paths; where a mail folder and another share a path, the mail folder
// comes second. The caller must not modify the slice.
func (a *Archive) Folders() []*Folder { return a.folders }

// AttachmentFiles returns the number of files in the archive that are not
// record files.
func (a *Archive) AttachmentFiles() int { return a.attachments }

// Defects returns what has been found wrong so far, by opening, listing and
// reading attachments: each defect once, in the order first found. The defects
// of one record are in its [Item.Defects].
func (a *Archive) Defects() []item.Defect { return a.log.defects() }

// located is an entry with the number of bytes it covers in the file.
type located struct {
	entry  *zip.Entry
	length int64
}

// walk goes through the directory, calling every for each entry looked at and
// fn for each that the limits admit, until fn returns false. It records the
// limits it applies; the result is the same on every pass.
func (a *Archive) walk(every func(*zip.Entry), fn func(located) bool) error {
	l := &a.cfg.limits
	var count, directory, total int64
	most := l.MaxTotalBytes
	if most == 0 {
		most = max(128<<20, min(a.size, math.MaxInt64/64)*64)
	}
	var pending *zip.Entry
	flush := func(next int64) bool {
		if pending == nil {
			return true
		}
		e := pending
		pending = nil
		// An entry runs to the next one; the last is measured by its parts.
		length := next - e.Offset
		if length <= 0 {
			length = 30 + int64(len(e.RawName)) + e.CompressedSize
		}
		return fn(located{e, length})
	}
	for e, err := range a.zip.Entries() {
		if err != nil {
			if failed := a.src.failure(); failed != nil {
				return failed
			}
			a.log.add(DefectArchiveUnreadable, "")
			break
		}
		if every != nil {
			every(e)
		}
		if !flush(e.Offset) {
			return nil
		}
		count++
		directory += directoryRecord + int64(len(e.RawName)+len(e.Extra)+len(e.RawComment))
		if count > l.MaxEntries || directory > l.MaxDirectoryBytes {
			a.log.add(DefectArchiveLimit, "")
			break
		}
		if e.Size < 0 || e.Size > most-total {
			a.log.add(DefectArchiveLimit, e.Name)
			continue
		}
		total += e.Size
		if e.Mode()&(fs.ModeSymlink|fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket) != 0 {
			a.log.add(DefectUnrecognisedEntry, e.Name)
			continue
		}
		pending = e
	}
	flush(0)
	return nil
}

func isRecordFile(e *zip.Entry) bool {
	n := len(e.Name)
	return !e.IsDir() && n > 4 && strings.EqualFold(e.Name[n-4:], ".xml") &&
		!strings.Contains("/"+e.Name, "/"+attachmentsDir+"/")
}

// place returns the folder an entry belongs to. ok is false when the path is
// deeper than the limit.
func (a *Archive) place(name string) (names []string, mail, ok bool) {
	rest, local := strings.CutPrefix(name, localDir)
	if !local {
		rest = name
	}
	cut := strings.LastIndexByte(rest, '/')
	if cut < 0 {
		return nil, false, true
	}
	dir := rest[:cut]
	if local {
		if dir == messagesDir {
			return nil, true, true
		}
		if below, found := strings.CutPrefix(dir, messagesDir+"/"); found {
			dir, mail = below, true
		}
	}
	// Splitting stops one past the limit, whatever the length of the name.
	limit := a.cfg.limits.MaxFolderDepth
	for dir != "" {
		var first string
		first, dir, _ = strings.Cut(dir, "/")
		if mail && first == attachmentsDir {
			break
		}
		if first == "" {
			continue
		}
		if len(names) == limit {
			return nil, mail, false
		}
		names = append(names, first)
	}
	return names, mail, true
}

// scan notes what one entry says about the folders and counts.
func (a *Archive) scan(e *zip.Entry) {
	record := isRecordFile(e)
	if !record && !e.IsDir() {
		a.attachments++
	}
	names, mail, ok := a.place(e.Name)
	if !ok {
		a.log.add(DefectFolderLimit, e.Name)
		return
	}
	// The other trees have a folder where they have records, or are one of
	// the known ones.
	if !mail && !record && !(e.IsDir() && strings.HasPrefix(e.Name, localDir) && len(names) > 0 && slices.Contains(kindDirs, names[0])) {
		return
	}
	// Each folder's path is a prefix of the whole, so one copy of it serves
	// every folder the entry adds.
	joined := strings.Join(names, "/")
	owned := ""
	var parent *Folder
	length := -1
	for i, name := range names {
		length += len(name) + 1
		f := a.folder[folderKey{joined[:length], mail}]
		if f == nil {
			if len(a.folders) >= a.cfg.limits.MaxFolders {
				a.log.add(DefectFolderLimit, e.Name)
				return
			}
			if owned == "" {
				owned = strings.Clone(joined)
			}
			f = &Folder{Name: owned[length-len(name) : length], Mail: mail, path: owned[:length], archive: a, parent: parent}
			if parent != nil {
				f.Path = parent.Path[:i:i]
			}
			f.Path = append(f.Path, f.Name)
			a.folder[folderKey{f.path, mail}] = f
			a.folders = append(a.folders, f)
		}
		parent = f
	}
}

// folderOf returns the key of the listed folder holding a record file, ok false
// when the folder limits left it out.
func (a *Archive) folderOf(name string) (key folderKey, path []string, ok bool) {
	names, mail, ok := a.place(name)
	if !ok {
		return folderKey{}, nil, false
	}
	key = folderKey{strings.Join(names, "/"), mail}
	if len(names) == 0 {
		return key, nil, true
	}
	f := a.folder[key]
	if f == nil {
		return key, nil, false
	}
	return key, f.Path, true
}

// Items lists every record in the order of the zip directory, and within a file
// in the order of the document. An error is an I/O failure and ends the
// sequence.
func (a *Archive) Messages() iter.Seq2[*Item, error] {
	return func(yield func(*Item, error) bool) {
		index := map[folderKey]int64{}
		err := a.walk(nil, func(l located) bool {
			if !isRecordFile(l.entry) {
				return true
			}
			key, _, ok := a.folderOf(l.entry.Name)
			if !ok {
				return true
			}
			n := index[key]
			more := a.readEntry(l, &n, yield)
			index[key] = n
			return more
		})
		if err != nil {
			yield(nil, err)
		}
	}
}

func (a *Archive) indexRecords() {
	a.records = map[folderKey][]located{}
	a.recordsErr = a.walk(nil, func(l located) bool {
		if isRecordFile(l.entry) {
			if key, _, ok := a.folderOf(l.entry.Name); ok {
				a.records[key] = append(a.records[key], l)
			}
		}
		return true
	})
}

// attachment returns the entry an attachment URL names, nil when there is none.
// Of two entries with one name the first is used.
func (a *Archive) attachment(name string) (*zip.Entry, error) {
	a.indexOnce.Do(func() {
		a.index = map[string]*zip.Entry{}
		a.indexErr = a.walk(nil, func(l located) bool {
			if e := l.entry; !e.IsDir() && !isRecordFile(e) {
				if _, ok := a.index[e.Name]; !ok {
					a.index[e.Name] = e
				}
			}
			return true
		})
	})
	return a.index[name], a.indexErr
}

// readEntry reads a record file and yields its records. It returns false when
// the listing is to stop.
func (a *Archive) readEntry(l located, index *int64, yield func(*Item, error) bool) bool {
	e := l.entry
	_, path, _ := a.folderOf(e.Name)
	_, mail, _ := a.place(e.Name)

	var damaged bool
	if a.cfg.recovery {
		// Damage must be known before the first item is given away.
		err := a.drain(e)
		if failed := a.src.failure(); failed != nil {
			yield(nil, failed)
			return false
		}
		if err != nil {
			damaged = true
			a.entryFailed(e.Name, err)
			a.log.add(DefectEntryDamaged, e.Name)
			a.damage.add(Damage{Kind: DamagedEntry, Offset: e.Offset, Length: l.length, Entry: e.Name})
			a.noteDamage()
		}
	}

	r, err := e.Open()
	if err != nil {
		if failed := a.src.failure(); failed != nil {
			yield(nil, failed)
			return false
		}
		a.entryFailed(e.Name, err)
		return true
	}
	defer r.Close()
	// A record of a few bytes is still an item to build. The default ties their
	// number to the bytes the file takes in the archive, which real records are
	// far larger than.
	records := a.cfg.limits.MaxRecords
	if records == 0 {
		records = int(min(1024+l.length, math.MaxInt32))
	}
	seen, capped := 0, false
	var listErr error
	emit := func(el *Element, place int) bool {
		if seen++; seen > records {
			capped = true
			return false
		}
		it, err := a.newItem(el, l, place, path, mail, *index, damaged)
		if err != nil {
			listErr = err
			return false
		}
		*index++
		return yield(it, nil)
	}
	limited := &limitedReader{r: r, left: a.cfg.limits.MaxXMLBytes}
	stopped, err := readRecords(limited, &a.cfg.limits, emit, func(c item.Code) { a.log.add(c, e.Name) })
	switch {
	case listErr != nil:
		yield(nil, listErr)
		return false
	case capped:
		a.log.add(DefectArchiveLimit, e.Name)
	case stopped:
		return false
	case err == nil:
	case a.src.failure() != nil:
		yield(nil, a.src.failure())
		return false
	case errors.Is(err, errTooLarge):
		a.log.add(DefectXMLTooLarge, e.Name)
	case errors.Is(err, errMalformed):
		// A document cut off by damage is reported by what cut it.
		if !damaged {
			a.log.add(DefectXMLMalformed, e.Name)
		}
	default:
		a.entryFailed(e.Name, err)
	}
	return true
}

// entryFailed records why the zip layer could not read an entry.
func (a *Archive) entryFailed(name string, err error) {
	if errors.Is(err, zip.ErrLimit) {
		a.log.add(DefectArchiveLimit, name)
		return
	}
	a.log.add(DefectEntryUnreadable, name)
}

func (a *Archive) drain(e *zip.Entry) error {
	r, err := e.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = io.Copy(io.Discard, &limitedReader{r: r, left: a.cfg.limits.MaxXMLBytes})
	if errors.Is(err, errTooLarge) {
		return nil
	}
	return err
}

var errTooLarge = errors.New("olm: record file over the limit")

// limitedReader fails, rather than ending, when there is more than left bytes.
type limitedReader struct {
	r    io.Reader
	left int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.left < 0 {
		return 0, errTooLarge
	}
	if int64(len(p))-1 > l.left {
		p = p[:l.left+1]
	}
	n, err := l.r.Read(p)
	if int64(n) > l.left {
		n = int(l.left)
		l.left = -1
		return n, errTooLarge
	}
	l.left -= int64(n)
	return n, err
}
