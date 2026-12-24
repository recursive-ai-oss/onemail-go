package convert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"recursiveai.org/go/onemail/emlx"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
	"recursiveai.org/go/onemail/mbox"
	"recursiveai.org/go/onemail/pst"
)

// itemsDir holds the appointments, tasks and contacts met on the way to a mail
// store.
const itemsDir = "_items"

// NewSink makes the sink [Store] would write through. The destination must not
// exist, or be an empty directory where the target is a directory; nothing is
// made there before the first entry or Commit.
func NewSink(destination string, to item.Format, opts ...Option) (Sink, error) {
	return newConfig(opts).newSink(destination, to)
}

func (c *config) newSink(destination string, to item.Format) (Sink, error) {
	if err := checkTarget(to); err != nil {
		return nil, err
	}
	if c.store.addToExisting {
		if to != item.FormatPST || c.store.compactLayout {
			return nil, fmt.Errorf("%w: only a conversion to a PST adds to what exists", ErrTarget)
		}
		return c.newAppendSink(destination)
	}
	info, err := os.Lstat(destination)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		info = nil
	case err != nil:
		return nil, err
	}
	oneFile := to == item.FormatPST || to == item.FormatMbox && filepath.Ext(destination) != "" && (info == nil || !info.IsDir())
	if info != nil {
		empty := false
		if !oneFile {
			// A link to an empty directory will do.
			if entries, err := os.ReadDir(destination); err == nil {
				empty = len(entries) == 0
			}
		}
		if !empty {
			return nil, fmt.Errorf("%w: %s: %w", ErrDestination, destination, fs.ErrExist)
		}
	}
	side := &fileSink{root: filepath.Join(destination, itemsDir), to: to, names: folderNames{limit: maxPath}}
	switch to {
	case item.FormatPST:
		return &pstSink{c: c, dst: destination}, nil
	case item.FormatMbox:
		s := &mboxSink{c: c, dst: destination, single: oneFile, side: side,
			names: folderNames{sep: "/", limit: maxPath, reserved: []string{itemsDir, "_root", "_root.mbox"}}}
		if oneFile {
			side.root = filepath.Join(filepath.Dir(destination), itemsDir)
			side.mustBeNew = true
		}
		return s, nil
	case item.FormatMaildir:
		return &maildirSink{dst: destination, side: side, keywords: map[string]map[string]bool{},
			names: folderNames{sep: ".", noDots: true, limit: 200}}, nil
	case item.FormatEMLX:
		return &appleSink{dst: destination, side: side,
			names: folderNames{sep: "/", limit: maxPath, suffix: ".mbox", reserved: []string{itemsDir + ".mbox"}}}, nil
	}
	s := &fileSink{root: destination, to: to, names: folderNames{limit: maxPath}}
	if to == item.FormatEML {
		s.side = side
		s.names.reserved = []string{itemsDir}
	}
	return s, nil
}

// checkOverlap refuses a destination inside the source, which a conversion
// would go on reading.
func checkOverlap(source, destination string) error {
	src, err := resolve(source)
	if err != nil {
		return err
	}
	dst, err := resolve(destination)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(src, dst); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return fmt.Errorf("%w: %s is inside the source", ErrDestination, destination)
	}
	return nil
}

// resolve follows the links of as much of a path as exists.
func resolve(name string) (string, error) {
	name, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	rest := ""
	for {
		if real, err := filepath.EvalSymlinks(name); err == nil {
			return filepath.Join(real, rest), nil
		}
		parent := filepath.Dir(name)
		if parent == name {
			return filepath.Join(name, rest), nil
		}
		rest = filepath.Join(filepath.Base(name), rest)
		name = parent
	}
}

// sourceReader notes the errors of reading, so that a damaged item is not
// taken for a failing destination.
type sourceReader struct {
	r   io.Reader
	err error
}

func (s *sourceReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

func skipped(err error) error { return fmt.Errorf("%w: %w", ErrSkipItem, err) }

func setTime(name string, t time.Time) {
	if !t.IsZero() {
		// A file system that cannot keep the time still has the message.
		_ = os.Chtimes(name, t, t)
	}
}

// createFile writes content to a new file, and leaves none behind when that
// fails.
func createFile(name string, content item.Content) error {
	r, err := content.Open()
	if err != nil {
		return skipped(err)
	}
	defer r.Close()
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	in := &sourceReader{r: r}
	_, err = io.Copy(f, in)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(name)
		if in.err != nil {
			return skipped(in.err)
		}
	}
	return err
}

func renamed(e *StoreEntry, n folderName) {
	if n.changed {
		e.lose(strings.Join(e.Folder, "/"), item.LossApproximated, CodeFolderNameChanged,
			"the folder has another name in the destination")
	}
}

// state reports the flags and keywords of a message that a target drops.
func dropState(e *StoreEntry, flags item.Flags, keywords bool) {
	if e.Flags&flags != 0 {
		e.lose("flags", item.LossDropped, CodeFlagsNotCarried, "the destination does not keep these flags")
	}
	if keywords && len(e.Keywords) > 0 {
		e.lose("keywords", item.LossDropped, CodeKeywordsNotCarried, "the destination does not keep keywords")
	}
}

// fileSink writes one file for each item under directories that follow the
// source's folders.
type fileSink struct {
	root      string
	to        item.Format
	side      *fileSink // for calendar and contact entries
	names     folderNames
	count     map[string]int
	mustBeNew bool // root must not hold anything yet
}

func (s *fileSink) Write(ctx context.Context, e *StoreEntry) (string, error) {
	if s.side != nil && e.Kind != EntryMessage {
		location, err := s.side.Write(ctx, e)
		return path.Join(itemsDir, location), err
	}
	if s.mustBeNew {
		if entries, err := os.ReadDir(s.root); err == nil && len(entries) > 0 {
			return "", fmt.Errorf("%w: %s: %w", ErrDestination, s.root, fs.ErrExist)
		}
		s.mustBeNew = false
	}
	folder := s.names.get(e.Folder)
	renamed(e, folder)
	if s.to == item.FormatEML && e.Kind == EntryMessage {
		dropState(e, ^item.FlagRecent, true)
	}
	dir := filepath.Join(s.root, filepath.FromSlash(folder.path))
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", err
	}
	if s.count == nil {
		s.count = map[string]int{}
	}
	subject := safeName(e.Subject, maxSubject)
	if subject != "" {
		subject = "-" + subject
	}
	for {
		s.count[folder.path]++
		name := fmt.Sprintf("%d%s%s", s.count[folder.path], subject, e.Extension)
		err := createFile(filepath.Join(dir, name), e.Content)
		if errors.Is(err, fs.ErrExist) && !errors.Is(err, ErrSkipItem) {
			continue
		}
		if err != nil {
			return "", err
		}
		setTime(filepath.Join(dir, name), e.Received)
		return path.Join(folder.path, name), nil
	}
}

func (s *fileSink) Commit() error {
	return os.MkdirAll(s.root, 0o777)
}

func (s *fileSink) Close() error { return nil }

// publish moves a finished file to its name, never over another.
func publish(tmp, dst string) error {
	err := os.Link(tmp, dst)
	if err == nil {
		return os.Remove(tmp)
	}
	if !errors.Is(err, fs.ErrExist) {
		// A file system without hard links.
		if _, serr := os.Lstat(dst); errors.Is(serr, fs.ErrNotExist) {
			return os.Rename(tmp, dst)
		}
	}
	return fmt.Errorf("%w: %s: %w", ErrDestination, dst, err)
}

// workDir makes a directory beside a file that is to appear only when it is
// complete.
func workDir(dst string) (string, error) {
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o777); err != nil {
		return "", err
	}
	return os.MkdirTemp(parent, ".onemail-*")
}

type mboxSink struct {
	c      *config
	dst    string
	single bool
	work   string
	side   *fileSink
	names  folderNames

	path  string // of the open file
	file  *os.File
	w     *mbox.Writer
	paths map[string]string // folder to the file made for it
}

func (s *mboxSink) options() []mbox.Option {
	var opts []mbox.Option
	if s.c.store.variant != mbox.VariantUnknown {
		opts = append(opts, mbox.WithVariant(s.c.store.variant))
	}
	if s.c.store.mboxCRLF {
		opts = append(opts, mbox.WithCRLF())
	}
	return opts
}

// open makes the writer of a folder's file the current one.
func (s *mboxSink) open(folder string) error {
	if name, ok := s.paths[folder]; ok && name == s.path && s.w != nil {
		return nil
	}
	if err := s.closeFile(); err != nil {
		return err
	}
	if s.paths == nil {
		s.paths = map[string]string{}
	}
	if name, ok := s.paths[folder]; ok {
		f, err := os.OpenFile(name, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		w, err := mbox.NewAppendWriter(f, s.options()...)
		if err != nil {
			f.Close()
			return err
		}
		s.path, s.file, s.w = name, f, w
		return nil
	}
	var stem string
	switch {
	case s.single:
		work, err := workDir(s.dst)
		if err != nil {
			return err
		}
		s.work = work
		stem = filepath.Join(work, "messages")
	case folder == "":
		stem = filepath.Join(s.dst, "_root")
	default:
		stem = filepath.Join(s.dst, filepath.FromSlash(folder))
	}
	if err := os.MkdirAll(filepath.Dir(stem), 0o777); err != nil {
		return err
	}
	name := stem + ".mbox"
	for i := 2; ; i++ {
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
		if errors.Is(err, fs.ErrExist) {
			name = fmt.Sprintf("%s-%d.mbox", stem, i)
			continue
		}
		if err != nil {
			return err
		}
		s.paths[folder] = name
		s.path, s.file, s.w = name, f, mbox.NewWriter(f, s.options()...)
		return nil
	}
}

func (s *mboxSink) closeFile() error {
	if s.w == nil {
		return nil
	}
	err := s.w.Close()
	if cerr := s.file.Close(); err == nil {
		err = cerr
	}
	s.w, s.file = nil, nil
	return err
}

func (s *mboxSink) Write(ctx context.Context, e *StoreEntry) (string, error) {
	if e.Kind != EntryMessage {
		location, err := s.side.Write(ctx, e)
		return path.Join(itemsDir, location), err
	}
	data, sender, date, err := s.c.mboxMessage(e)
	if err != nil {
		return "", skipped(err)
	}
	folder := ""
	if s.single {
		if len(e.Folder) > 0 {
			e.lose(strings.Join(e.Folder, "/"), item.LossDropped, CodeFolderFlattened, "one file holds every folder")
		}
	} else {
		n := s.names.get(e.Folder)
		renamed(e, n)
		folder = n.path
	}
	if err := s.open(folder); err != nil {
		return "", err
	}
	if err := s.w.WriteMessage(bytes.NewReader(data), sender, date); err != nil {
		return "", err
	}
	if s.single {
		return filepath.Base(s.dst), nil
	}
	rel, err := filepath.Rel(s.dst, s.path)
	return filepath.ToSlash(rel), err
}

func (s *mboxSink) Commit() error {
	if !s.single {
		if err := s.closeFile(); err != nil {
			return err
		}
		return os.MkdirAll(s.dst, 0o777)
	}
	if err := s.open(""); err != nil {
		return err
	}
	name := s.path
	if err := s.closeFile(); err != nil {
		return err
	}
	return publish(name, s.dst)
}

func (s *mboxSink) Close() error {
	err := s.closeFile()
	if s.work != "" {
		if rerr := os.RemoveAll(s.work); err == nil {
			err = rerr
		}
		s.work = ""
	}
	return err
}

// mboxMessage is what an mbox record is made of: the message, with its flags
// and keywords in the header fields mail programs use when it has none, and
// the envelope's sender and date.
func (c *config) mboxMessage(e *StoreEntry) (data []byte, sender string, date time.Time, err error) {
	if data, err = readContent(e.Content); err != nil {
		return nil, "", date, err
	}
	sender = strings.Map(func(r rune) rune {
		if r <= ' ' || r == 0x7F {
			return '_'
		}
		return r
	}, e.Sender)
	if sender == "" {
		sender = "MAILER-DAEMON"
	}
	switch {
	case !e.Received.IsZero():
		date = e.Received
	case !e.Sent.IsZero():
		date = e.Sent
	default:
		date = time.Unix(0, 0)
		e.lose("From line", item.LossApproximated, CodeEnvelopeDateUnknown, "the message has no date")
	}
	data = addStatus(e, data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		e.lose("body", item.LossApproximated, CodeFinalLineEndingAdded, "a record ends with a line ending")
	}
	return data, sender, date, nil
}

// headerEnd is where the empty line after the header begins, the length of
// data when there is none, and whether the header already states a status.
func headerEnd(data []byte) (end int, stated bool) {
	for end < len(data) {
		n := bytes.IndexByte(data[end:], '\n') + 1
		if n == 0 {
			n = len(data) - end
		}
		line := data[end : end+n]
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			return end, stated
		}
		for _, name := range []string{"status:", "x-status:", "x-keywords:"} {
			stated = stated || len(line) >= len(name) && strings.EqualFold(string(line[:len(name)]), name)
		}
		end += n
	}
	return end, stated
}

func keywordList(e *StoreEntry) []string {
	var out []string
	changed := false
	for _, k := range e.Keywords {
		clean := strings.Map(func(r rune) rune {
			if r <= ' ' || r == 0x7F || unicode.IsSpace(r) {
				return '_'
			}
			return r
		}, k)
		changed = changed || clean != k
		if clean != "" && !slices.Contains(out, clean) {
			out = append(out, clean)
		}
	}
	if changed {
		e.lose("keywords", item.LossApproximated, CodeKeywordsNormalized, "a keyword holds no space")
	}
	return out
}

func addStatus(e *StoreEntry, data []byte) []byte {
	if e.Flags&^item.FlagRecent == 0 && len(e.Keywords) == 0 {
		return data
	}
	end, stated := headerEnd(data)
	if stated {
		return data
	}
	eol := "\n"
	if i := bytes.IndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		eol = "\r\n"
	}
	var status, xstatus string
	if e.Flags.Has(item.FlagSeen) {
		status = "R"
	}
	if status != "" && !e.Flags.Has(item.FlagRecent) {
		status += "O"
	}
	for _, f := range []struct {
		flag   item.Flags
		letter string
	}{{item.FlagAnswered, "A"}, {item.FlagFlagged, "F"}, {item.FlagDraft, "T"}, {item.FlagDeleted, "D"}} {
		if e.Flags.Has(f.flag) {
			xstatus += f.letter
		}
	}
	var fields strings.Builder
	for _, f := range [][2]string{{"Status", status}, {"X-Status", xstatus}, {"X-Keywords", strings.Join(keywordList(e), " ")}} {
		if f[1] != "" {
			fields.WriteString(f[0] + ": " + f[1] + eol)
		}
	}
	dropState(e, item.FlagForwarded, false)
	if fields.Len() == 0 {
		return data
	}
	e.lose("flags", item.LossApproximated, CodeFlagsWrittenAsHeader, "written as Status, X-Status and X-Keywords fields")
	out := slices.Clone(data[:end])
	if end > 0 && out[end-1] != '\n' {
		out = append(out, eol...)
	}
	out = append(out, fields.String()...)
	return append(out, data[end:]...)
}

// maxKeywords is how many keywords a Maildir folder has letters for.
const maxKeywords = 26

// maxKeywordName is the longest keyword name a Maildir takes.
const maxKeywordName = 255

type maildirSink struct {
	dst      string
	side     *fileSink
	names    folderNames
	store    *maildir.Store
	folders  map[string]*maildir.Folder
	keywords map[string]map[string]bool // by folder
}

func (s *maildirSink) folder(name string) (*maildir.Folder, error) {
	if s.store == nil {
		if err := os.MkdirAll(s.dst, 0o777); err != nil {
			return nil, err
		}
		// Every mailbox has an inbox, whatever it holds.
		for _, sub := range []string{"cur", "new", "tmp"} {
			if err := os.MkdirAll(filepath.Join(s.dst, sub), 0o777); err != nil {
				return nil, err
			}
		}
		store, err := maildir.OpenStore(s.dst)
		if err != nil {
			return nil, err
		}
		s.store, s.folders = store, map[string]*maildir.Folder{}
	}
	if f := s.folders[name]; f != nil {
		return f, nil
	}
	f, err := s.store.CreateFolder(name)
	if err != nil {
		return nil, err
	}
	s.folders[name] = f
	return f, nil
}

func (s *maildirSink) Write(ctx context.Context, e *StoreEntry) (string, error) {
	if e.Kind != EntryMessage {
		location, err := s.side.Write(ctx, e)
		return path.Join(itemsDir, location), err
	}
	n := s.names.get(e.Folder)
	renamed(e, n)
	f, err := s.folder(n.path)
	if err != nil {
		return "", err
	}
	known := s.keywords[n.path]
	if known == nil {
		known = map[string]bool{}
		s.keywords[n.path] = known
	}
	var keywords []string
	dropped := false
	for _, k := range keywordList(e) {
		if len(k) > maxKeywordName {
			e.lose("keywords", item.LossDropped, CodeKeywordsNotCarried, "a keyword is too long for a Maildir")
			continue
		}
		if !known[k] && len(known) >= maxKeywords {
			dropped = true
			continue
		}
		known[k] = true
		keywords = append(keywords, k)
	}
	if dropped {
		e.lose("keywords", item.LossDropped, CodeKeywordsNotCarried, "a folder has 26 keywords at most")
	}
	r, err := e.Content.Open()
	if err != nil {
		return "", skipped(err)
	}
	defer r.Close()
	in := &sourceReader{r: r}
	m, err := f.Deliver(in, e.Flags, keywords...)
	if err != nil {
		if in.err != nil {
			return "", skipped(in.err)
		}
		return "", err
	}
	setTime(filepath.Join(s.dst, filepath.FromSlash(m.Path)), e.Received)
	return m.Path, nil
}

func (s *maildirSink) Commit() error {
	_, err := s.folder("")
	return err
}

func (s *maildirSink) Close() error { return nil }

// appleSink writes <folder>.mbox/Messages/<n>.emlx, as Apple Mail keeps mail.
type appleSink struct {
	dst   string
	side  *fileSink
	names folderNames
	count map[string]int
}

func emlxBytes(e *StoreEntry) ([]byte, error) {
	data, err := readContent(e.Content)
	if err != nil {
		return nil, err
	}
	dropState(e, 0, true)
	var b bytes.Buffer
	err = emlx.Write(&b, data, emlx.Info{Flags: e.Flags, DateReceived: e.Received, DateSent: e.Sent})
	return b.Bytes(), err
}

func (s *appleSink) Write(ctx context.Context, e *StoreEntry) (string, error) {
	if e.Kind != EntryMessage {
		location, err := s.side.Write(ctx, e)
		return path.Join(itemsDir, location), err
	}
	n := s.names.get(e.Folder)
	renamed(e, n)
	data, err := emlxBytes(e)
	if err != nil {
		return "", skipped(err)
	}
	rel := path.Join(n.path, "Messages")
	dir := filepath.Join(s.dst, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", err
	}
	if s.count == nil {
		s.count = map[string]int{}
	}
	for {
		s.count[rel]++
		name := fmt.Sprintf("%d.emlx", s.count[rel])
		err := createFile(filepath.Join(dir, name), item.Bytes(data))
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		setTime(filepath.Join(dir, name), e.Received)
		return path.Join(rel, name), nil
	}
}

func (s *appleSink) Commit() error { return os.MkdirAll(s.dst, 0o777) }

func (s *appleSink) Close() error { return nil }

// pstSink builds a new PST. Folders of the source are folders under "Top of
// Personal Folders"; a source PST's own such folder becomes that one.
type pstSink struct {
	c       *config
	dst     string
	work    string
	b       *pst.Builder
	folders map[string]*pst.FolderWriter
}

func (s *pstSink) start() error {
	if s.b != nil {
		return nil
	}
	work, err := workDir(s.dst)
	if err != nil {
		return err
	}
	s.work = work
	s.b, err = pst.Create(filepath.Join(work, "store.pst"))
	s.folders = map[string]*pst.FolderWriter{}
	return err
}

// target is the folder of the new store for a source folder.
func (s *pstSink) target(folder, classes []string, ipm bool, class string) (*pst.FolderWriter, error) {
	if err := s.start(); err != nil {
		return nil, err
	}
	at, first := s.b.IPMSubtree(), 0
	switch {
	case ipm:
		first = 1
	case s.c.store.compactLayout:
		at = s.b.Root()
	}
	key := at.Path()
	for i := first; i < len(folder); i++ {
		key += "\x00" + folder[i]
		next := s.folders[key]
		if next == nil {
			of := ""
			if i < len(classes) {
				of = classes[i]
			}
			if of == "" && i == len(folder)-1 {
				of = class
			}
			name := folder[i]
			if name == "" {
				name = "_"
			}
			var err error
			if next, err = at.GetOrCreateFolder(name, of); err != nil {
				return nil, err
			}
			s.folders[key] = next
		}
		at = next
	}
	return at, nil
}

// folder makes a source folder that may hold nothing.
func (s *pstSink) folder(folder, classes []string, ipm bool) error {
	if !ipm || !inFolder(folder, s.c.store.folder) {
		return nil
	}
	_, err := s.target(folder, classes, ipm, "")
	return err
}

type folderSink interface {
	folder(folder, classes []string, ipm bool) error
}

func containerClass(class string) string {
	switch {
	case hasClass(class, "IPM.Appointment"):
		return "IPF.Appointment"
	case hasClass(class, "IPM.Contact"), hasClass(class, "IPM.DistList"):
		return "IPF.Contact"
	case hasClass(class, "IPM.Task"):
		return "IPF.Task"
	}
	return ""
}

func (s *pstSink) Write(_ context.Context, e *StoreEntry) (string, error) {
	if e.Message == nil {
		return "", skipped(errors.New("convert: an entry without properties"))
	}
	f, err := s.target(e.Folder, e.classes, e.ipm, containerClass(e.Message.Class()))
	if err != nil {
		return "", err
	}
	before := len(s.b.Defects())
	if _, err := f.AddMessage(e.Message); err != nil {
		// A builder that cannot go on answers everything with the error that
		// broke it; any other answer means this message alone is at fault.
		if _, probe := f.AddMessage(nil); probe == err {
			return "", err
		}
		return "", skipped(err)
	}
	writingLosses(e, s.b.Defects()[before:])
	return strings.Join(e.Folder, "/"), nil
}

func (s *pstSink) Commit() error {
	if err := s.start(); err != nil {
		return err
	}
	if _, err := s.b.Complete(); err != nil {
		return err
	}
	if err := s.b.Close(); err != nil {
		return err
	}
	return publish(filepath.Join(s.work, "store.pst"), s.dst)
}

func (s *pstSink) Close() error {
	var err error
	if s.b != nil {
		err = s.b.Close()
	}
	if s.work != "" {
		if rerr := os.RemoveAll(s.work); err == nil {
			err = rerr
		}
		s.work = ""
	}
	return err
}

// CompactPST writes the live folders and messages of a PST or OST into a new
// PST, which has no free space and nothing deleted left in it. Folder
// properties other than name and class, and associated messages (views and
// rules), are not carried. It is [Store] to [item.FormatPST] otherwise, but for
// folders outside the user's tree, which stay where they are.
func CompactPST(ctx context.Context, source, destination string, opts ...Option) (StoreReport, error) {
	c := newConfig(opts)
	c.store.compactLayout = true
	src, err := c.openSource(source, item.FormatPST)
	if err == nil && (src.isDir || src.format != item.FormatPST) {
		err = fmt.Errorf("%w: %s is not a PST or OST", ErrSource, source)
	}
	if err != nil {
		return StoreReport{}, err
	}
	return c.run(ctx, source, item.FormatPST, destination, func() (Sink, error) { return c.newSink(destination, item.FormatPST) })
}
