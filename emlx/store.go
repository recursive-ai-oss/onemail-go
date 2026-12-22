package emlx

import (
	"cmp"
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"recursiveai.org/go/onemail/internal/formaterr"
)

// ErrFormat is returned for a directory that is no Apple Mail bundle.
var ErrFormat = formaterr.New("emlx: not an Apple Mail bundle")

// maxBundleDepth is how deep below a bundle a Messages directory is looked for:
// newer layouts nest it under <GUID>/Data and further numbered directories.
const maxBundleDepth = 8

// Store is an Apple Mail mailbox directory. It holds no open file.
type Store struct {
	// Info is the bundle's Info.plist, nil when there is none that can be
	// read.
	Info map[string]any

	fsys  fs.FS
	files []bundleFile
}

type bundleFile struct {
	dir, name string
	number    int64
	partial   bool
}

// OpenStore reads the bundle in the named directory.
func OpenStore(dir string) (*Store, error) { return NewStore(os.DirFS(dir)) }

// NewStore reads the bundle at the top of fsys: the numbered .emlx files of
// every directory named Messages, down to eight levels. It returns [ErrFormat]
// when there is no such directory. The files of fsys must implement io.ReaderAt
// or io.Seeker.
func NewStore(fsys fs.FS) (*Store, error) {
	b := &Store{fsys: fsys}
	type dir struct {
		path  string
		depth int
	}
	found := false
	stack := []dir{{".", 0}}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := fs.ReadDir(fsys, d.path)
		if err != nil {
			return nil, err
		}
		messages := d.depth > 0 && path.Base(d.path) == "Messages"
		found = found || messages
		for _, e := range entries {
			switch {
			case messages:
				if f, ok := bundleName(e.Name()); ok && !e.IsDir() {
					f.dir = d.path
					b.files = append(b.files, f)
				}
			case e.IsDir() && e.Name() != "Attachments" && d.depth < maxBundleDepth:
				stack = append(stack, dir{path.Join(d.path, e.Name()), d.depth + 1})
			}
		}
	}
	if !found {
		return nil, ErrFormat
	}
	slices.SortFunc(b.files, func(x, y bundleFile) int {
		return cmp.Or(cmp.Compare(x.dir, y.dir), cmp.Compare(x.number, y.number), cmp.Compare(x.name, y.name))
	})
	if f, err := fsys.Open("Info.plist"); err == nil {
		data, err := io.ReadAll(io.LimitReader(f, maxPlistBytes+1))
		f.Close()
		if err != nil {
			return nil, err
		}
		if v, err := ParsePlist(data); err == nil {
			b.Info, _ = v.(map[string]any)
		}
	}
	return b, nil
}

// bundleName reads "<number>.emlx" and "<number>.partial.emlx".
func bundleName(name string) (bundleFile, bool) {
	stem, ok := strings.CutSuffix(name, ".emlx")
	if !ok {
		return bundleFile{}, false
	}
	stem, partial := strings.CutSuffix(stem, ".partial")
	n, err := strconv.ParseUint(stem, 10, 63)
	return bundleFile{name: name, number: int64(n), partial: partial}, err == nil
}

// Len returns the number of messages.
func (b *Store) Len() int { return len(b.files) }

// Messages lists the messages, by directory and then by number. An error is an
// I/O failure and ends the sequence.
func (b *Store) Messages() iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		for i, f := range b.files {
			m, err := b.message(f)
			if err != nil {
				yield(nil, err)
				return
			}
			m.Position = i
			if !yield(m, nil) {
				return
			}
		}
	}
}

func (b *Store) message(f bundleFile) (*Message, error) {
	name := path.Join(f.dir, f.name)
	fsys := b.fsys
	m := &Message{Number: f.number, Path: name, Partial: f.partial,
		open: func() (io.ReaderAt, io.Closer, error) {
			r, _, closer, err := openFS(fsys, name)
			return r, closer, err
		}}
	if f.partial {
		m.AttachmentsDir = path.Join(path.Dir(f.dir), "Attachments", strconv.FormatInt(f.number, 10))
	}
	r, size, closer, err := openFS(fsys, name)
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	return m, m.load(r, size)
}

// openFS opens a file for random access.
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
	return nil, 0, nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("emlx: the file system's files allow no random access")}
}

// seekerAt serves ReadAt for a file that can only seek.
type seekerAt struct {
	mu sync.Mutex
	r  io.ReadSeeker
}

func (s *seekerAt) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.r.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(s.r, p)
}
