package dbx

import (
	"errors"
	"io"
	"io/fs"
	"iter"
	"math"
	"os"

	"recursiveai.org/go/onemail/internal/formaterr"
	"recursiveai.org/go/onemail/item"
)

// ErrFormat is returned for input that is not an Outlook Express file or store.
var ErrFormat = formaterr.New("dbx: not an Outlook Express file")

// File is one .dbx file. It is safe for concurrent use if its io.ReaderAt is,
// as *os.File and *bytes.Reader are.
type File struct {
	kind   Kind
	src    source
	closer io.Closer

	declared int
	root     int64
}

// Open opens the named .dbx file. Close it when done; messages listed from it
// can be read only until then.
func Open(name string, opts ...Option) (*File, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	d, err := NewFile(f, info.Size(), opts...)
	if err != nil {
		f.Close()
		return nil, err
	}
	d.closer = f
	return d, nil
}

// NewFile reads a .dbx file of size bytes from r. It returns [ErrFormat] when
// the first bytes are not those of an Outlook Express file. A file cut off
// inside its header opens, with [DefectTruncatedHeader], and lists nothing.
func NewFile(r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	limits := newConfig(opts).limits
	return newFile(source{r: r, size: size, limits: limits, log: &defectLog{max: limits.MaxDefects}})
}

func newFile(src source) (*File, error) {
	most := src.limits.MaxTotalTextBytes
	if most == 0 {
		most = max(1<<20, min(src.size, math.MaxInt64/4)*4)
	}
	src.texts = &textBudget{left: most, granted: map[int]int64{}}
	var head [headerRoot + 4]byte
	n := min(max(src.size, 0), int64(len(head)))
	if err := src.read(head[:n], 0); err != nil {
		return nil, err
	}
	f := &File{kind: Detect(head[:n]), src: src}
	if f.kind == KindUnknown {
		return nil, ErrFormat
	}
	if src.size < headerSize {
		f.src.report(DefectTruncatedHeader, 0)
		return f, nil
	}
	f.declared = int(le.Uint32(head[headerEntries:]))
	f.root = int64(le.Uint32(head[headerRoot:]))
	return f, nil
}

// Close closes the file if [Open] opened it.
func (f *File) Close() error {
	if f.closer == nil {
		return nil
	}
	return f.closer.Close()
}

// Kind says what the file holds.
func (f *File) Kind() Kind { return f.kind }

// Size returns the length of the file.
func (f *File) Size() int64 { return f.src.size }

// DeclaredEntries returns the number of records the header states. Listing
// reads what the index holds, which in a damaged file may differ.
func (f *File) DeclaredEntries() int { return f.declared }

// IndexOffset returns the position of the root of the index, 0 when the file
// has none.
func (f *File) IndexOffset() int64 { return f.root }

// Defects returns what has been found wrong with the file so far, by opening,
// listing and reading it: each defect once, in the order first found.
func (f *File) Defects() []item.Defect { return f.src.log.defects() }

// Messages lists the messages of a message database in index order; other kinds
// of file have none. An error is an I/O failure and ends the sequence.
func (f *File) Messages() iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		if f.kind != KindMessages {
			return
		}
		src := f.src
		err := listMessages(&src, func(m *Message) bool {
			m.open = func() (*source, io.Closer, error) { return &src, nil, nil }
			return yield(m, nil)
		})
		if err != nil {
			yield(nil, err)
		}
	}
}

// Folders lists the records of Folders.dbx in index order; other kinds of file
// have none. An error is an I/O failure and ends the sequence.
func (f *File) Folders() iter.Seq2[*FolderRecord, error] {
	return func(yield func(*FolderRecord, error) bool) {
		if f.kind != KindFolders {
			return
		}
		position := 0
		err := f.src.walk(func(r *Record) bool {
			position++
			return yield(folderRecord(r, position-1), nil)
		})
		if err != nil {
			yield(nil, err)
		}
	}
}

func listMessages(s *source, yield func(*Message) bool) error {
	position := 0
	return s.walk(func(r *Record) bool {
		m := message(r, position)
		position++
		if m.TextOffset == 0 {
			d := s.defect(DefectAmbiguousNoMessageText, r.Offset)
			m.Defects = append(m.Defects, d)
			s.log.add(d)
		}
		return yield(m)
	})
}

// openFS opens a file of a store for random access.
func openFS(fsys fs.FS, name string) (io.ReaderAt, int64, io.Closer, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, 0, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, nil, err
	}
	switch r := f.(type) {
	case io.ReaderAt:
		return r, info.Size(), f, nil
	case io.ReadSeeker:
		return &seekerAt{r: r}, info.Size(), f, nil
	}
	f.Close()
	return nil, 0, nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("dbx: the file system's files allow no random access")}
}
