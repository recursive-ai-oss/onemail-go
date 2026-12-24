package convert

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/dbx"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/emlx"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/mbox"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/sniff"
	"recursiveai.org/go/onemail/tnef"
)

// maxTextFile is the largest calendar or card file that is read: such a file
// is held in memory whole.
const maxTextFile = 64 << 20

// srcItem is one item as its source holds it. It is usable only until the
// walk moves on.
type srcItem struct {
	folder  []string
	classes []string // PST container classes of folder
	ipm     bool     // folder[0] is a PST's subtree of user folders

	// Exactly one of mime, mapi, olm and text is set, unless err is.
	mime *eml.Message
	mapi *mapi.Message
	olm  *olm.Item
	text []byte // one iCalendar or vCard stream
	card bool   // text is a vCard

	view item.Item
	raw  item.Content // the message's own bytes, with mime

	flags             item.Flags
	keywords          []string
	stateful          bool // the source records what flags says
	received, sentFor time.Time

	err error // why the item cannot be read
}

func (s *srcItem) subject() string {
	if s.view == nil {
		return ""
	}
	v, _ := s.view.Subject()
	return v
}

func (s *srcItem) date(source item.DateSource) time.Time {
	if s.view != nil {
		if d, ok := s.view.Date(source); ok {
			return d.Time
		}
	}
	return time.Time{}
}

func (s *srcItem) sent() time.Time {
	if s.view != nil {
		if d, ok := s.view.Sent(); ok {
			return d.Time
		}
	}
	return s.sentFor
}

// arrival is when the item arrived, or failing that when it was sent.
func (s *srcItem) arrival() time.Time {
	if !s.received.IsZero() {
		return s.received
	}
	if t := s.date(item.DateDelivery); !t.IsZero() {
		return t
	}
	return s.sent()
}

type source struct {
	path   string
	isDir  bool
	format item.Format
}

func (c *config) openSource(name string, to item.Format) (*source, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	s := &source{path: name, isDir: info.IsDir()}
	if s.isDir {
		return s, nil
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a file", ErrSource, name)
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if s.format, err = detectFile(f, info.Size(), name); err != nil {
		return nil, err
	}
	if s.format == "" {
		return nil, fmt.Errorf("%w: %s is of no recognised format", ErrSource, name)
	}
	return s, nil
}

// detectFile says what a file holds, "" when nothing that can be converted.
// The content decides; the name only when the content says nothing.
func detectFile(r io.ReaderAt, size int64, name string) (item.Format, error) {
	format, err := sniff.ReaderAt(r, size)
	if err != nil {
		return sniff.Unknown, err
	}
	if format == sniff.Unknown {
		format = sniff.ByName(name)
		if format == item.FormatEML || format == item.FormatMHTML {
			// A message with no header block; nothing empty or binary.
			head := make([]byte, min(size, 4096))
			if _, err := r.ReadAt(head, 0); err != nil && err != io.EOF {
				return sniff.Unknown, err
			}
			if size == 0 || bytes.IndexByte(head, 0) >= 0 {
				format = sniff.Unknown
			}
		}
	}
	switch format {
	case sniff.CompoundFile:
		return sniff.Unknown, nil
	case item.FormatMHTML:
		return item.FormatEML, nil
	case item.FormatOST:
		return item.FormatPST, nil
	case item.FormatOFT:
		return item.FormatMSG, nil
	}
	return format, nil
}

// walker lists the items of a source, one at a time.
type walker struct {
	c       *config
	to      item.Format
	item    func(*srcItem) error
	defects func([]item.Defect)
	// folder, when set, is told of every folder of a PST, empty ones too.
	folder func(folder, classes []string, ipm bool) error
}

func (w *walker) walk(s *source) error {
	if s.isDir {
		return w.tree(s.path)
	}
	return w.file(s.path, s.format, nil, nil)
}

func unreadable(folder []string, err error) *srcItem { return &srcItem{folder: folder, err: err} }

// tree walks a directory: a store of its own, or files and directories that
// each are items or stores. It keeps its own stack, so depth costs no
// recursion.
func (w *walker) tree(root string) error {
	type dir struct {
		path   string
		folder []string
	}
	stack := []dir{{path: root}}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		top := d.path == root
		entries, err := os.ReadDir(d.path)
		if err != nil {
			if top {
				return err
			}
			if err := w.item(unreadable(d.folder, err)); err != nil {
				return err
			}
			continue
		}
		isStore, err := w.store(d.path, d.folder, entries)
		if err != nil {
			return err
		}
		if isStore {
			// What a conversion to a Maildir put aside is beside the folders.
			if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.IsDir() && e.Name() == itemsDir }) {
				stack = append(stack, dir{filepath.Join(d.path, itemsDir), d.folder})
			}
			continue
		}
		var subdirs []dir
		for _, e := range entries {
			name := filepath.Join(d.path, e.Name())
			switch {
			case e.IsDir():
				folder := d.folder
				switch {
				case strings.HasSuffix(e.Name(), ".mbox") && len(e.Name()) > len(".mbox"):
					folder = below(folder, strings.TrimSuffix(e.Name(), ".mbox"))
				case e.Name() == "Messages" && holdsOnlyEMLX(name):
				// A conversion's own side directory: its folders are those
				// of the mail beside it.
				case e.Name() == itemsDir:
				default:
					folder = below(folder, e.Name())
				}
				subdirs = append(subdirs, dir{name, folder})
			case e.Type().IsRegular():
				if err := w.entry(name, d.folder); err != nil {
					return err
				}
			default:
				if err := w.item(unreadable(d.folder, fmt.Errorf("%s: not a regular file, not followed", e.Name()))); err != nil {
					return err
				}
			}
		}
		slices.Reverse(subdirs)
		stack = append(stack, subdirs...)
	}
	return nil
}

func below(folder []string, name string) []string { return append(slices.Clip(folder), name) }

func holdsOnlyEMLX(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".emlx") {
			return false
		}
	}
	return len(entries) > 0
}

// entry reads one regular file of a directory. A file that holds many items
// adds its own name to the folder.
func (w *walker) entry(name string, folder []string) error {
	f, err := os.Open(name)
	if err != nil {
		return w.item(unreadable(folder, err))
	}
	info, err := f.Stat()
	var format item.Format
	if err == nil {
		format, err = detectFile(f, info.Size(), name)
	}
	f.Close()
	if err == nil && format == "" {
		err = fmt.Errorf("%w: %s is of no recognised format", ErrSource, filepath.Base(name))
	}
	if err != nil {
		return w.item(unreadable(folder, err))
	}
	base := filepath.Base(name)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	switch format {
	case item.FormatPST, item.FormatOLM, item.FormatDBX, item.FormatMbox:
		// "_root.mbox" is what a conversion to mbox calls the top folder.
		if !(format == item.FormatMbox && stem == "_root") {
			folder = below(folder, stem)
		}
	}
	return w.file(name, format, folder, folder)
}

// store reads dir when it is a store in itself.
func (w *walker) store(dir string, folder []string, entries []fs.DirEntry) (bool, error) {
	fsys := os.DirFS(dir)
	format, err := sniff.FS(fsys)
	if err != nil {
		return false, err
	}
	switch {
	case format == sniff.DBXStore:
		s, err := dbx.NewStore(fsys)
		if err != nil {
			return false, err
		}
		for m, err := range s.Messages() {
			if err != nil {
				return true, err
			}
			if err := w.item(w.dbxItem(m, append(slices.Clone(folder), m.Folder...))); err != nil {
				return true, err
			}
		}
		w.defects(s.Defects())
		// Whatever else is there is not the store's: walk it.
		rest := slices.DeleteFunc(slices.Clone(entries), func(e fs.DirEntry) bool {
			return !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".dbx")
		})
		for _, e := range rest {
			if e.Type().IsRegular() {
				if err := w.entry(filepath.Join(dir, e.Name()), folder); err != nil {
					return true, err
				}
			}
		}
		return true, nil
	// A directory that only holds bundles lower down is walked, so that its
	// other files are read too.
	case format == sniff.AppleMailBundle && strings.HasSuffix(filepath.Base(dir), ".mbox"):
		b, err := emlx.NewStore(fsys)
		if err != nil {
			return false, err
		}
		for m, err := range b.Messages() {
			if err != nil {
				return true, err
			}
			at := slices.Clone(folder)
			for _, part := range strings.Split(path.Dir(m.Path), "/") {
				if stem, ok := strings.CutSuffix(part, ".mbox"); ok {
					at = append(at, stem)
				}
			}
			if err := w.item(w.emlxItem(m, at)); err != nil {
				return true, err
			}
		}
		return true, nil
	}
	if format != sniff.MaildirFolder && format != sniff.MaildirRoot {
		return false, nil
	}
	s, err := maildir.OpenStore(dir)
	if err != nil {
		return false, err
	}
	for _, f := range s.Folders() {
		at := slices.Clone(folder)
		if f.Name != "" {
			// Maildir++ writes the hierarchy into one name with dots.
			at = append(at, strings.Split(f.Name, ".")...)
		}
		for m, err := range f.Messages() {
			if err != nil {
				// The other folders are still converted.
				if err := w.item(unreadable(at, err)); err != nil {
					return true, err
				}
				break
			}
			it := w.mail(at, m.Open, m.Size, m.Item)
			it.flags, it.keywords, it.stateful, it.received = m.Flags, m.Keywords, true, m.Modified.UTC()
			if err := w.item(it); err != nil {
				return true, err
			}
		}
	}
	w.defects(s.Defects())
	return true, nil
}

type lazy struct {
	open func() (io.ReadCloser, error)
	size func() (int64, error)
}

func (l lazy) Open() (io.ReadCloser, error) { return l.open() }
func (l lazy) Size() (int64, error)         { return l.size() }

// mail makes the item of a stored MIME message.
func (w *walker) mail(folder []string, open func() (io.ReadCloser, error), size func() (int64, error),
	parse func(...eml.Option) (*eml.Message, error)) *srcItem {
	m, err := parse(w.c.store.mime...)
	if err != nil {
		return unreadable(folder, err)
	}
	return &srcItem{folder: folder, mime: m, view: m, raw: lazy{open, size}}
}

func (w *walker) dbxItem(m *dbx.Message, folder []string) *srcItem {
	it := w.mail(folder, m.Open, m.Size, m.Item)
	it.flags, it.stateful, it.received, it.sentFor = m.Flags, true, m.Received, m.Sent
	return it
}

func (w *walker) emlxItem(m *emlx.Message, folder []string) *srcItem {
	it := w.mail(folder, m.Open, m.Size, m.Item)
	it.flags, it.stateful = m.Flags, m.Metadata.HasFlagWord
	it.received, it.sentFor = m.Metadata.DateReceived, m.Metadata.DateSent
	return it
}

// file reads a file of a known format. folder is where its items are, and
// prefix what a store's own folders go below.
func (w *walker) file(name string, format item.Format, folder, prefix []string) error {
	fail := func(err error) error { return w.item(unreadable(folder, err)) }
	// A broken store inside a directory is one unreadable item; as the whole
	// source it is the conversion that fails.
	failStore := func(err error) error {
		if prefix == nil {
			return fmt.Errorf("%w: %w", ErrSource, err)
		}
		return fail(err)
	}
	switch format {
	case item.FormatPST:
		return w.pst(name, prefix, failStore)
	case item.FormatOLM:
		a, err := olm.Open(name)
		if err != nil {
			return failStore(err)
		}
		defer a.Close()
		for it, err := range a.Messages() {
			if err != nil {
				return err
			}
			at := append(slices.Clone(prefix), it.Provenance().Folder...)
			s := &srcItem{folder: at, olm: it, view: it}
			s.keywords = it.Categories()
			if it.Kind() == item.KindMessage {
				if e := it.Element(); e != nil {
					s.stateful = true
					// The schema writes a flag as a number, as "1E0".
					if v, _ := strconv.ParseFloat(strings.TrimSpace(e.ChildText("OPFMessageGetIsRead")), 64); v != 0 {
						s.flags |= item.FlagSeen
					}
				}
			}
			if err := w.item(s); err != nil {
				return err
			}
		}
		w.defects(a.Defects())
		return nil
	case item.FormatDBX:
		f, err := dbx.Open(name)
		if err != nil {
			return failStore(err)
		}
		defer f.Close()
		for m, err := range f.Messages() {
			if err != nil {
				return err
			}
			if err := w.item(w.dbxItem(m, folder)); err != nil {
				return err
			}
		}
		w.defects(f.Defects())
		return nil
	case item.FormatMbox:
		f, err := mbox.Open(name)
		if err != nil {
			return failStore(err)
		}
		defer f.Close()
		for m, err := range f.Messages() {
			if err != nil {
				return err
			}
			it := w.mail(folder, m.Open, m.Size, m.Item)
			it.flags, it.keywords = m.Flags, m.Keywords
			it.stateful = m.Status != "" || m.XStatus != ""
			it.received = m.Envelope.Date.Time
			if err := w.item(it); err != nil {
				return err
			}
		}
		w.defects(f.Defects())
		return nil
	case item.FormatMSG:
		f, err := msg.Open(name)
		if err != nil {
			return fail(err)
		}
		defer f.Close()
		return w.item(mapiItem(f.Message(), folder))
	case item.FormatTNEF:
		f, err := tnef.Open(name)
		if err != nil {
			return fail(err)
		}
		defer f.Close()
		return w.item(mapiItem(f.Message(), folder))
	case item.FormatEMLX:
		m, err := emlx.Open(name)
		if err != nil {
			return fail(err)
		}
		return w.item(w.emlxItem(m, folder))
	case item.FormatEML:
		f, err := os.Open(name)
		if err != nil {
			return fail(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return fail(err)
		}
		m, err := eml.ParseReaderAt(f, info.Size(), w.c.store.mime...)
		if err != nil {
			return fail(err)
		}
		s := &srcItem{folder: folder, mime: m, view: m, raw: item.File(name)}
		// A file by itself keeps its state only in the header fields an mbox
		// record would have.
		s.flags, s.keywords, s.stateful = headerState(m)
		return w.item(s)
	}
	return w.textFile(name, format, folder)
}

// headerState reads Status, X-Status and X-Keywords (RFC 4155 leaves them to
// the programs that write them).
func headerState(m *eml.Message) (flags item.Flags, keywords []string, stated bool) {
	h := &m.Root.Header
	status, xstatus := h.Get("Status"), h.Get("X-Status")
	for _, l := range status + xstatus {
		switch l {
		case 'R':
			flags |= item.FlagSeen
		case 'A':
			flags |= item.FlagAnswered
		case 'F':
			flags |= item.FlagFlagged
		case 'T':
			flags |= item.FlagDraft
		case 'D':
			flags |= item.FlagDeleted
		}
	}
	keywords = strings.FieldsFunc(h.Get("X-Keywords"), func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
	return flags, keywords, status != "" || xstatus != ""
}

func mapiItem(m *mapi.Message, folder []string) *srcItem {
	s := &srcItem{folder: folder, mapi: m, view: m, stateful: true}
	s.flags, s.keywords = mapiState(m)
	return s
}

// textFile reads a calendar or card file in any of its forms. A calendar is
// one item; each card of a card file is one.
func (w *walker) textFile(name string, format item.Format, folder []string) error {
	fail := func(err error) error { return w.item(unreadable(folder, err)) }
	f, err := os.Open(name)
	if err != nil {
		return fail(err)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTextFile+1))
	f.Close()
	if err != nil {
		return fail(err)
	}
	if len(data) > maxTextFile {
		return fail(fmt.Errorf("%w: a calendar or card file over %d bytes", item.ErrLimit, maxTextFile))
	}
	var doc *cl.Document
	switch format {
	case item.FormatJCal, item.FormatJCard:
		doc, err = cl.FromJSON(data)
	case item.FormatXCal, item.FormatXCard:
		doc, err = cl.FromXML(data)
	default:
		doc, err = cl.Parse(data)
	}
	if err != nil {
		return fail(err)
	}
	if format != item.FormatICS && format != item.FormatVCard {
		data = doc.Encode()
		if doc, err = cl.Parse(data); err != nil {
			return fail(err)
		}
	}
	if format == item.FormatICS || format == item.FormatJCal || format == item.FormatXCal {
		s := &srcItem{folder: folder, text: data}
		if items := calendar.FromDocument(doc).Items(); len(items) > 0 {
			s.view = items[0]
		}
		return w.item(s)
	}
	cards := contact.FromDocument(doc).Cards()
	if len(cards) == 0 {
		return fail(fmt.Errorf("%w: no card", ErrSource))
	}
	for _, card := range cards {
		s := &srcItem{folder: folder, text: data, card: true, view: card}
		if len(cards) > 1 {
			start, end := card.Range()
			if start < 0 || end > int64(len(data)) || start >= end {
				return fail(fmt.Errorf("%w: a card cannot be taken apart", ErrSource))
			}
			s.text = data[start:end]
		}
		if err := w.item(s); err != nil {
			return err
		}
	}
	return nil
}

// pst reads a PST or OST folder by folder. Search folders only point at
// messages of other folders, and associated messages are a mail program's own
// settings: neither are items.
func (w *walker) pst(name string, prefix []string, fail func(error) error) error {
	store, err := pst.Open(name)
	if err != nil {
		return fail(err)
	}
	defer store.Close()
	// The top of the user's folders is the folder the store names, whatever it
	// is called: another may bear the same name.
	var top *pst.Folder
	if id, ok := store.Properties().Binary(mapi.ID(0x35E0)); ok && len(id) >= 4 {
		// The last four bytes of a store's entry identifier are the node
		// (MS-PST section 2.4.3.2).
		if f, ok := store.Folder(pstNID(binary.LittleEndian.Uint32(id[len(id)-4:]))); ok && f.Depth == 1 {
			top = f
		}
	}
	for _, f := range store.Folders() {
		if f.Search {
			continue
		}
		var classes []string
		var first *pst.Folder // the folder below the root that f is or is in
		for p := f; p != nil && p.Parent() != nil; p = p.Parent() {
			classes = append(classes, p.ContainerClass())
			first = p
		}
		slices.Reverse(classes)
		at := append(slices.Clone(prefix), f.Path()...)
		isIPM := len(prefix) == 0 && top != nil && first == top
		classes = append(make([]string, len(prefix)), classes...)
		if w.folder != nil && len(at) > 0 {
			if err := w.folder(at, classes, isIPM); err != nil {
				return stop{err}
			}
		}
		for m, err := range f.Messages() {
			if err != nil {
				return err
			}
			s := mapiItem(m.Message, at)
			s.classes, s.ipm = classes, isIPM
			if err := w.item(s); err != nil {
				return err
			}
		}
	}
	w.defects(store.Defects())
	return nil
}
