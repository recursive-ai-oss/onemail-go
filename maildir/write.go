package maildir

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/item"
)

// The errors of writing.
var (
	// ErrReadOnly: the store's file system does not implement [FS].
	ErrReadOnly = errors.New("maildir: the file system cannot be written")
	// ErrName: a folder name, unique name, path or keyword that could not be
	// stored as given or would leave the mailbox.
	ErrName = errors.New("maildir: invalid name")
	// ErrKeywords: a folder holds no more than 26 keywords.
	ErrKeywords = errors.New("maildir: the folder has no free keyword letter")
)

func (s *Store) writable() (FS, error) {
	if w, ok := s.fsys.(FS); ok {
		return w, nil
	}
	return nil, ErrReadOnly
}

// plain reports whether s can be a file name or part of one.
func plain(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f || r == '/' || r == '\\' })
}

// uniqueName is plain but for "\", which the escaped host of a default name
// holds. Windows file systems refuse it.
func uniqueName(s string) bool { return plain(strings.ReplaceAll(s, `\`, "")) }

// CreateFolder makes the folder of that name, "" for the inbox, with cur, new
// and tmp, and returns it. One that exists is completed. A name may not hold a
// path separator or control character, start or end with "." or hold "..".
func (s *Store) CreateFolder(name string) (*Folder, error) {
	fsys, err := s.writable()
	if err != nil {
		return nil, err
	}
	if name != "" && (!plain(name) || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..")) {
		return nil, ErrName
	}
	f := s.newFolder(name)
	for _, sub := range []string{"cur", "new", "tmp"} {
		if err := fsys.MkdirAll(path.Join(f.dir(), sub)); err != nil {
			return nil, err
		}
	}
	if name != "" {
		// Maildir++ marks a folder so that a delivery agent can tell it from a
		// mailbox.
		w, err := fsys.Create(path.Join(f.dir(), folderMarker))
		if err == nil {
			err = w.Close()
		}
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, found := slices.BinarySearchFunc(s.folders, name, func(f *Folder, name string) int { return strings.Compare(f.Name, name) })
	if found {
		return s.folders[i], nil
	}
	s.folders = slices.Insert(s.folders, i, f)
	return f, nil
}

// attempts is how many unique names are tried before giving up.
const attempts = 100

// own names a temporary file of the library's own, which leaves the caller's
// names to messages.
func (s *Store) own() string {
	return "onemail." + strconv.FormatInt(time.Now().UnixNano(), 10) + ".P" + strconv.Itoa(os.Getpid()) +
		"Q" + strconv.FormatUint(deliveries.Add(1), 10)
}

// temporary writes a new file in the tmp directory of a folder and syncs it. On
// an error nothing is left behind.
func (s *Store) temporary(fsys FS, dir string, next func() string, r io.Reader) (unique, name string, err error) {
	var w io.WriteCloser
	for i := 0; ; i++ {
		unique = next()
		if !uniqueName(unique) || strings.HasPrefix(unique, ".") || strings.ContainsRune(unique, ':') || strings.Contains(unique, ";2,") {
			return "", "", ErrName
		}
		name = path.Join(dir, "tmp", unique)
		if w, err = fsys.Create(name); err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || i == attempts {
			return "", "", err
		}
	}
	_, err = io.Copy(w, r)
	if f, ok := w.(interface{ Sync() error }); ok && err == nil {
		err = f.Sync()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		fsys.Remove(name)
		return "", "", err
	}
	return unique, name, nil
}

func syncDir(fsys FS, name string) error {
	if d, ok := fsys.(interface{ SyncDir(string) error }); ok {
		return d.SyncDir(name)
	}
	return nil
}

// keywordLetters returns the letters of the keywords in the folder, giving a
// letter to each that has none and rewriting dovecot-keywords in one step.
func (s *Store) keywordLetters(fsys FS, dir string, keywords []string) (string, error) {
	if len(keywords) == 0 {
		return "", nil
	}
	for _, k := range keywords {
		if len(k) > 255 || k != strings.TrimSpace(k) || k == "" || strings.ContainsAny(k, "\r\n\x00") {
			return "", ErrName
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name := path.Join(dir, dovecotKeywords)
	data, err := fs.ReadFile(fsys, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	var table [26]string
	lines(data, func(line string, _ int) {
		if i, keyword, ok := keywordLine(line); ok {
			table[i] = keyword
		}
	})
	var letters []byte
	added := false
	for _, k := range keywords {
		i := slices.Index(table[:], k)
		if i < 0 {
			if i = slices.Index(table[:], ""); i < 0 {
				return "", ErrKeywords
			}
			table[i] = k
			if len(data) > 0 && data[len(data)-1] != '\n' {
				data = append(data, '\n')
			}
			data = fmt.Appendf(data, "%d %s\n", i, k)
			added = true
		}
		letters = append(letters, byte('a'+i))
	}
	if added {
		_, tmp, err := s.temporary(fsys, dir, s.own, bytes.NewReader(data))
		if err != nil {
			return "", err
		}
		if err := fsys.Rename(tmp, name, true); err != nil {
			fsys.Remove(tmp)
			return "", err
		}
	}
	slices.Sort(letters)
	return string(slices.Compact(letters)), nil
}

// Deliver adds the message r holds, byte for byte. Without flags or keywords it
// goes into new, otherwise into cur with them in its name; item.FlagRecent is
// ignored. The message is written under tmp and synced first, so that a partial
// one is never listed.
func (f *Folder) Deliver(r io.Reader, flags item.Flags, keywords ...string) (*Message, error) {
	s := f.store
	fsys, err := s.writable()
	if err != nil {
		return nil, err
	}
	dir := f.dir()
	// A folder made by other software may lack tmp.
	for _, sub := range []string{"cur", "new", "tmp"} {
		if err := fsys.MkdirAll(path.Join(dir, sub)); err != nil {
			return nil, err
		}
	}
	letters, err := s.keywordLetters(fsys, dir, keywords)
	if err != nil {
		return nil, err
	}
	unique, tmp, err := s.temporary(fsys, dir, s.c.unique, r)
	if err != nil {
		return nil, err
	}
	n := Name{Unique: unique, Flags: flags &^ item.FlagRecent, KeywordLetters: letters}
	sub, file := "new", unique
	if n.letters() != "" {
		sub, file = "cur", n.withInfo(s.c.separator)
	}
	return s.place(fsys, f, tmp, sub, file, false)
}

// place moves a file to its name in cur or new and returns its message.
func (s *Store) place(fsys FS, f *Folder, from, sub, file string, all bool) (*Message, error) {
	to := path.Join(f.dir(), sub, file)
	if from != to {
		if err := fsys.Rename(from, to, false); err != nil {
			if path.Base(path.Dir(from)) == "tmp" {
				fsys.Remove(from)
			}
			return nil, err
		}
		if err := syncDir(fsys, path.Join(f.dir(), sub)); err != nil {
			return nil, err
		}
	}
	info, err := fs.Stat(fsys, to)
	if err != nil {
		return nil, err
	}
	control, err := s.readControl(f.dir(), all)
	if err != nil {
		return nil, err
	}
	m := s.message(f, sub, info, control)
	m.Position = -1
	return m, nil
}

// split takes apart the path of a message file: "[.folder/]cur|new/name".
func (s *Store) split(name string) (f *Folder, sub, file string, err error) {
	if !fs.ValidPath(name) {
		return nil, "", "", ErrName
	}
	parts := strings.Split(name, "/")
	folder := ""
	if len(parts) == 3 && len(parts[0]) > 1 && parts[0][0] == '.' && parts[0] != ".." {
		folder, parts = parts[0][1:], parts[1:]
	}
	if len(parts) != 2 || parts[0] != "cur" && parts[0] != "new" || !plain(parts[1]) || strings.HasPrefix(parts[1], ".") {
		return nil, "", "", ErrName
	}
	return s.newFolder(folder), parts[0], parts[1], nil
}

// Message returns the message at a path such as ".Sent/cur/name". Its Position
// is -1.
func (s *Store) Message(name string) (*Message, error) {
	f, sub, _, err := s.split(name)
	if err != nil {
		return nil, err
	}
	info, err := fs.Stat(s.fsys, name)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, ErrName
	}
	control, err := s.readControl(f.dir(), true)
	if err != nil {
		return nil, err
	}
	m := s.message(f, sub, info, control)
	m.Position = -1
	return m, nil
}

// SetFlags replaces the flags and keywords of a message by renaming its file
// into cur, and returns the message under its new name. The unique part, letters
// with no meaning here and the content stay; item.FlagRecent is ignored.
func (s *Store) SetFlags(m *Message, flags item.Flags, keywords ...string) (*Message, error) {
	fsys, err := s.writable()
	if err != nil {
		return nil, err
	}
	f, _, _, err := s.split(m.Path)
	if err != nil {
		return nil, err
	}
	letters, err := s.keywordLetters(fsys, f.dir(), keywords)
	if err != nil {
		return nil, err
	}
	from := m.Path
	if _, err := fs.Stat(fsys, from); errors.Is(err, fs.ErrNotExist) {
		if p, ok := s.current(from); ok {
			from = p
		}
	}
	old := ParseName(path.Base(from))
	n := Name{Unique: old.Unique, Flags: flags &^ item.FlagRecent, KeywordLetters: letters,
		OtherFlags: old.OtherFlags, Extra: old.Extra}
	if err := fsys.MkdirAll(path.Join(f.dir(), "cur")); err != nil {
		return nil, err
	}
	return s.place(fsys, f, from, "cur", n.withInfo(s.c.separator), true)
}

// Copy writes every message of the store into dst under its own name, with the
// folders' control files byte for byte, and returns the number of messages.
// Modification times are kept where dst can set them. A name dst already has is
// an error.
func (s *Store) Copy(dst FS) (int, error) {
	to := &Store{fsys: dst, c: s.c}
	copied := 0
	for _, f := range s.Folders() {
		dir := f.dir()
		for _, sub := range []string{"cur", "new", "tmp"} {
			if err := dst.MkdirAll(path.Join(dir, sub)); err != nil {
				return copied, err
			}
		}
		for _, control := range []string{folderMarker, dovecotKeywords, dovecotUIDList, courierKeywords} {
			name := path.Join(dir, control)
			if _, err := fs.Stat(s.fsys, name); err != nil {
				continue
			}
			if err := dst.MkdirAll(path.Dir(name)); err != nil {
				return copied, err
			}
			if err := to.copyFile(dst, s.fsys, dir, name, name, time.Time{}); err != nil {
				return copied, err
			}
		}
		for m, err := range f.Messages() {
			if err != nil {
				return copied, err
			}
			from := m.Path
			if _, err := fs.Stat(s.fsys, from); errors.Is(err, fs.ErrNotExist) {
				if p, ok := s.current(from); ok {
					from = p
				}
			}
			if err := to.copyFile(dst, s.fsys, dir, from, from, m.Modified); err != nil {
				return copied, err
			}
			copied++
		}
	}
	return copied, nil
}

// copyFile copies a file by way of tmp, so that a partial copy is never listed.
func (s *Store) copyFile(dst FS, src fs.FS, dir, from, to string, modified time.Time) error {
	r, err := src.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	_, tmp, err := s.temporary(dst, dir, s.own, r)
	if err != nil {
		return err
	}
	if c, ok := dst.(interface{ Chtimes(string, time.Time) error }); ok && !modified.IsZero() {
		err = c.Chtimes(tmp, modified)
	}
	if err == nil {
		err = dst.Rename(tmp, to, false)
	}
	if err != nil {
		dst.Remove(tmp)
		return err
	}
	return syncDir(dst, path.Dir(to))
}
