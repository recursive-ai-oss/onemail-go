package maildir

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// FS is a file system a mailbox can be written in. Names are as in [io/fs]:
// relative, separated by "/".
//
// A file that Create returns is synced before it is renamed into place if it
// has a method Sync() error. An FS with a method SyncDir(name string) error has
// it called after a message is moved into a directory, and one with a method
// Chtimes(name string, modified time.Time) error keeps modification times when
// a mailbox is copied.
type FS interface {
	fs.FS
	// Create makes a new file for writing. It never replaces one: an existing
	// name gives an error matching fs.ErrExist.
	Create(name string) (io.WriteCloser, error)
	// Rename moves a file in one step. Unless replace is set, an existing
	// newname gives an error matching fs.ErrExist and is left alone.
	Rename(oldname, newname string, replace bool) error
	// Remove deletes a file or an empty directory.
	Remove(name string) error
	// MkdirAll makes a directory and any it lies in. An existing directory is
	// not an error.
	MkdirAll(name string) error
}

// Dir returns the FS of a directory on disk.
func Dir(dir string) FS { return dirFS(dir) }

type dirFS string

func (d dirFS) path(op, name string) (string, error) {
	if fs.ValidPath(name) {
		if local, err := filepath.Localize(name); err == nil {
			return filepath.Join(string(d), local), nil
		}
	}
	return "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
}

func (d dirFS) Open(name string) (fs.File, error) {
	p, err := d.path("open", name)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (d dirFS) ReadDir(name string) ([]fs.DirEntry, error) {
	p, err := d.path("readdir", name)
	if err != nil {
		return nil, err
	}
	return os.ReadDir(p)
}

func (d dirFS) Create(name string) (io.WriteCloser, error) {
	p, err := d.path("create", name)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (d dirFS) Rename(oldname, newname string, replace bool) error {
	from, err := d.path("rename", oldname)
	if err != nil {
		return err
	}
	to, err := d.path("rename", newname)
	if err != nil {
		return err
	}
	if replace {
		return os.Rename(from, to)
	}
	// A hard link takes a new name only if it is free, which renaming does not
	// promise.
	err = os.Link(from, to)
	if err == nil {
		return os.Remove(from)
	}
	if errors.Is(err, fs.ErrExist) || errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// The file system has no hard links.
	if _, err := os.Lstat(to); err == nil {
		return &fs.PathError{Op: "rename", Path: newname, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}

func (d dirFS) Remove(name string) error {
	p, err := d.path("remove", name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

func (d dirFS) MkdirAll(name string) error {
	p, err := d.path("mkdir", name)
	if err != nil {
		return err
	}
	return os.MkdirAll(p, 0o700)
}

func (d dirFS) SyncDir(name string) error {
	p, err := d.path("sync", name)
	if err != nil {
		return err
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	// Windows cannot sync a directory and has no need to.
	if err := f.Sync(); err != nil && filepath.Separator == '/' {
		return err
	}
	return nil
}

func (d dirFS) Chtimes(name string, modified time.Time) error {
	p, err := d.path("chtimes", name)
	if err != nil {
		return err
	}
	return os.Chtimes(p, modified, modified)
}

// MemFS is a file system in memory, for tests and for programs without a disk.
// It is safe for concurrent use. The zero MemFS is empty and ready to use. Files
// have the zero modification time unless Chtimes sets one.
type MemFS struct {
	mu    sync.RWMutex
	nodes map[string]*memNode // by name; "." is implied
}

type memNode struct {
	dir      bool
	data     []byte
	modified time.Time
}

var _ FS = (*MemFS)(nil)

func (m *MemFS) lookup(op, name string) (*memNode, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	if name == "." {
		return &memNode{dir: true}, nil
	}
	if n := m.nodes[name]; n != nil {
		return n, nil
	}
	return nil, &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
}

// Open implements fs.FS.
func (m *MemFS) Open(name string) (fs.File, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, err := m.lookup("open", name)
	if err != nil {
		return nil, err
	}
	info := memInfo{name: path.Base(name), memNode: *n}
	if n.dir {
		return &memDir{info: info, entries: m.list(name)}, nil
	}
	return &memFile{Reader: bytes.NewReader(n.data), info: info}, nil
}

// ReadDir implements fs.ReadDirFS.
func (m *MemFS) ReadDir(name string) ([]fs.DirEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, err := m.lookup("readdir", name)
	if err != nil {
		return nil, err
	}
	if !n.dir {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	return m.list(name), nil
}

func (m *MemFS) list(dir string) []fs.DirEntry {
	var out []fs.DirEntry
	for name, n := range m.nodes {
		if path.Dir(name) == dir {
			out = append(out, fs.FileInfoToDirEntry(memInfo{name: path.Base(name), memNode: *n}))
		}
	}
	slices.SortFunc(out, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return out
}

// parent checks that name can be made: its directory exists.
func (m *MemFS) parent(op, name string) error {
	if !fs.ValidPath(name) || name == "." {
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	n, err := m.lookup(op, path.Dir(name))
	if err == nil && !n.dir {
		err = &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	}
	return err
}

func (m *MemFS) put(name string, n *memNode) {
	if m.nodes == nil {
		m.nodes = map[string]*memNode{}
	}
	m.nodes[name] = n
}

// Create implements [FS].
func (m *MemFS) Create(name string) (io.WriteCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.parent("create", name); err != nil {
		return nil, err
	}
	if m.nodes[name] != nil {
		return nil, &fs.PathError{Op: "create", Path: name, Err: fs.ErrExist}
	}
	n := &memNode{}
	m.put(name, n)
	return &memWriter{fs: m, node: n}, nil
}

// Rename implements [FS]. Only files are renamed.
func (m *MemFS) Rename(oldname, newname string, replace bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.lookup("rename", oldname)
	if err != nil {
		return err
	}
	if err := m.parent("rename", newname); err != nil {
		return err
	}
	to := m.nodes[newname]
	switch {
	case n.dir || to != nil && to.dir:
		return &fs.PathError{Op: "rename", Path: oldname, Err: fs.ErrInvalid}
	case to != nil && !replace:
		return &fs.PathError{Op: "rename", Path: newname, Err: fs.ErrExist}
	}
	delete(m.nodes, oldname)
	m.put(newname, n)
	return nil
}

// Remove implements [FS].
func (m *MemFS) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.lookup("remove", name)
	if err != nil {
		return err
	}
	if name == "." || n.dir && len(m.list(name)) > 0 {
		return &fs.PathError{Op: "remove", Path: name, Err: errors.New("directory not empty")}
	}
	delete(m.nodes, name)
	return nil
}

// MkdirAll implements [FS].
func (m *MemFS) MkdirAll(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !fs.ValidPath(name) {
		return &fs.PathError{Op: "mkdir", Path: name, Err: fs.ErrInvalid}
	}
	if name == "." {
		return nil
	}
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '/' {
			continue
		}
		switch n := m.nodes[name[:i]]; {
		case n == nil:
			m.put(name[:i], &memNode{dir: true})
		case !n.dir:
			return &fs.PathError{Op: "mkdir", Path: name[:i], Err: fs.ErrExist}
		}
	}
	return nil
}

// Chtimes sets the modification time of a file.
func (m *MemFS) Chtimes(name string, modified time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.lookup("chtimes", name); err != nil {
		return err
	}
	if n := m.nodes[name]; n != nil {
		n.modified = modified
	}
	return nil
}

type memWriter struct {
	fs     *MemFS
	node   *memNode
	closed bool
}

func (w *memWriter) Write(p []byte) (int, error) {
	w.fs.mu.Lock()
	defer w.fs.mu.Unlock()
	if w.closed {
		return 0, fs.ErrClosed
	}
	w.node.data = append(w.node.data, p...)
	return len(p), nil
}

func (w *memWriter) Close() error {
	w.fs.mu.Lock()
	defer w.fs.mu.Unlock()
	w.closed = true
	return nil
}

type memInfo struct {
	name string
	memNode
}

func (i memInfo) Name() string       { return i.name }
func (i memInfo) Size() int64        { return int64(len(i.data)) }
func (i memInfo) ModTime() time.Time { return i.modified }
func (i memInfo) IsDir() bool        { return i.dir }
func (i memInfo) Sys() any           { return nil }
func (i memInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o700
	}
	return 0o600
}

type memFile struct {
	*bytes.Reader
	info memInfo
}

func (f *memFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *memFile) Close() error               { return nil }

type memDir struct {
	info    memInfo
	entries []fs.DirEntry
}

func (d *memDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *memDir) Close() error               { return nil }
func (d *memDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.name, Err: fs.ErrInvalid}
}

func (d *memDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 || n > len(d.entries) {
		if n > 0 && len(d.entries) == 0 {
			return nil, io.EOF
		}
		n = len(d.entries)
	}
	out := d.entries[:n:n]
	d.entries = d.entries[n:]
	return out, nil
}
