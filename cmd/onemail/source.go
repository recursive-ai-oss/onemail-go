package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	"recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/dbx"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/emlx"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
	"recursiveai.org/go/onemail/mbox"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/sniff"
	"recursiveai.org/go/onemail/tnef"
)

// errUnknown marks a file in no format this tool reads.
var errUnknown = errors.New("unknown format")

// entry is one item of a source.
type entry struct {
	// folder is the path of the item's folder, nil at the top.
	folder []string
	item   item.Item
	// document is the calendar or card file the item is part of.
	document *contentline.Document
	// raw opens the item as a MIME message, byte for byte; nil when the source
	// holds it in another form.
	raw      func() (io.ReadCloser, error)
	flags    item.Flags
	received time.Time
	// err says why the item could not be read; item is then nil.
	err error
}

// source is an opened input. walk gives its entries one at a time and stops at
// the first error that each returns or that ends the source.
type source struct {
	format string
	// store says that the input holds folders or items, rather than being one
	// item.
	store bool
	// document is the whole of a calendar or card file.
	document *contentline.Document
	walk     func(each func(*entry) error) error
	close    func()
}

func single(format string, e *entry) *source {
	return &source{format: format, walk: func(each func(*entry) error) error { return each(e) }}
}

// openSource opens a file or a store directory, telling the format by content.
// A directory that is not a store gives errUnknown.
func openSource(path string) (*source, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return openDirectory(path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	s, err := openFile(f, info.Size(), path)
	if err != nil {
		f.Close()
		return nil, err
	}
	inner := s.close
	s.close = func() {
		if inner != nil {
			inner()
		}
		f.Close()
	}
	return s, nil
}

func openFile(f *os.File, size int64, path string) (*source, error) {
	format, err := sniff.ReaderAt(f, size)
	if err != nil {
		return nil, err
	}
	if format == sniff.Unknown {
		format = sniff.ByName(path)
	}
	switch format {
	case item.FormatPST, item.FormatOST:
		return openPST(f, size)
	case item.FormatMSG, item.FormatOFT:
		m, err := msg.NewFile(f, size)
		if err != nil {
			return nil, err
		}
		return single(string(format), &entry{item: m.Message()}), nil
	case item.FormatTNEF:
		t, err := tnef.NewFile(f, size)
		if err != nil {
			return nil, err
		}
		return single("tnef", &entry{item: t.Message()}), nil
	case item.FormatDBX:
		return openDBXFile(f, size)
	case item.FormatOLM:
		a, err := olm.NewFile(f, size)
		if err != nil {
			return nil, err
		}
		return openOLM(a), nil
	case item.FormatMbox:
		return openMbox(mbox.NewFile(f, size)), nil
	case item.FormatEMLX:
		m, err := emlx.NewFile(f, size)
		if err != nil {
			return nil, err
		}
		return single("emlx", emlxEntry(m, nil)), nil
	case item.FormatICS, item.FormatVCard, item.FormatJCal, item.FormatJCard, item.FormatXCal, item.FormatXCard:
		return openContent(f, size, format)
	case item.FormatEML, item.FormatMHTML:
		m, err := eml.ParseReaderAt(f, size, mimeOptions()...)
		if err != nil {
			return nil, err
		}
		raw := func() (io.ReadCloser, error) { return io.NopCloser(io.NewSectionReader(f, 0, size)), nil }
		return single("eml", &entry{item: m, raw: raw}), nil
	}
	return nil, errUnknown
}

// mimeOptions shows a TNEF part of a message by what it holds; the message
// itself is not changed.
func mimeOptions() []eml.Option { return []eml.Option{eml.WithUnpacker(convert.UnpackTNEF)} }

// maxContent bounds a calendar or card file, which is read whole.
const maxContent = 256 << 20

// openContent reads iCalendar and vCard, as text, JSON or XML.
func openContent(f *os.File, size int64, format item.Format) (*source, error) {
	if size > maxContent {
		return nil, fmt.Errorf("calendar or card of %d bytes: %w", size, item.ErrLimit)
	}
	data := make([]byte, size)
	if _, err := f.ReadAt(data, 0); err != nil && err != io.EOF {
		return nil, err
	}
	var doc *contentline.Document
	var err error
	switch format {
	case item.FormatJCal, item.FormatJCard:
		doc, err = contentline.FromJSON(data)
	case item.FormatXCal, item.FormatXCard:
		doc, err = contentline.FromXML(data)
	default:
		doc, err = contentline.Parse(data)
	}
	if err != nil {
		return nil, err
	}
	cal := calendar.FromDocument(doc)
	cards := contact.FromDocument(doc)
	var items []item.Item
	for _, c := range cal.Items() {
		items = append(items, c)
	}
	for _, c := range cards.Cards() {
		items = append(items, c)
	}
	// A file of several entries or cards converts to one item of no kind.
	return &source{format: string(format), store: len(items) > 1, document: doc, walk: func(each func(*entry) error) error {
		for _, it := range items {
			if err := each(&entry{item: it, document: doc}); err != nil {
				return err
			}
		}
		return nil
	}}, nil
}

func openMbox(f *mbox.File) *source {
	return &source{format: "mbox", store: true, walk: func(each func(*entry) error) error {
		for m, err := range f.Messages() {
			if err != nil {
				return err
			}
			e := &entry{raw: m.Open, flags: m.Flags, received: m.Envelope.Date.Time}
			if it, err := m.Item(mimeOptions()...); err != nil {
				e.err = err
			} else {
				e.item = it
			}
			if err := each(e); err != nil {
				return err
			}
		}
		return nil
	}}
}

func emlxEntry(m *emlx.Message, folder []string) *entry {
	e := &entry{folder: folder, raw: m.Open, flags: m.Flags, received: m.Metadata.DateReceived}
	if it, err := m.Item(mimeOptions()...); err != nil {
		e.err = err
	} else {
		e.item = it
	}
	return e
}

func openDBXFile(f *os.File, size int64) (*source, error) {
	d, err := dbx.NewFile(f, size)
	if err != nil {
		return nil, err
	}
	return &source{format: "dbx", store: true, walk: func(each func(*entry) error) error {
		for m, err := range d.Messages() {
			if err != nil {
				return err
			}
			if err := each(dbxEntry(m)); err != nil {
				return err
			}
		}
		return nil
	}}, nil
}

func dbxEntry(m *dbx.Message) *entry {
	e := &entry{folder: m.Folder, raw: m.Open, flags: m.Flags}
	if it, err := m.Item(mimeOptions()...); err != nil {
		e.err = err
	} else {
		e.item = it
	}
	return e
}

func openOLM(a *olm.Archive) *source {
	return &source{format: "olm", store: true, walk: func(each func(*entry) error) error {
		for it, err := range a.Messages() {
			if err != nil {
				return err
			}
			// The archive's categories are a list of names, not items.
			if it.Kind() == item.KindOther {
				continue
			}
			e := &entry{folder: it.Provenance().Folder, item: it}
			if d, ok := it.Date(item.DateDelivery); ok {
				e.received = d.Time
			}
			if err := each(e); err != nil {
				return err
			}
		}
		return nil
	}}
}

func openPST(f *os.File, size int64) (*source, error) {
	s, err := pst.NewFile(f, size)
	if err != nil {
		return nil, err
	}
	format := "pst"
	if s.Format() == item.FormatOST {
		format = "ost"
	}
	return &source{format: format, store: true, walk: func(each func(*entry) error) error {
		for m, err := range s.Messages() {
			if err != nil {
				return err
			}
			e := &entry{item: m.Message}
			if m.Folder != nil {
				e.folder = m.Folder.Path()
			}
			if d, ok := m.Date(item.DateDelivery); ok {
				e.received = d.Time
			}
			if err := each(e); err != nil {
				return err
			}
		}
		return nil
	}}, nil
}

// openDirectory recognises the stores that are directories: an Apple Mail
// bundle, a Maildir and an Outlook Express store.
func openDirectory(path string) (*source, error) {
	fsys := os.DirFS(path)
	format, err := sniff.FS(fsys)
	if err != nil {
		return nil, err
	}
	switch format {
	case sniff.AppleMailBundle:
		b, err := emlx.OpenStore(path)
		if err != nil {
			return nil, err
		}
		return &source{format: "emlx", store: true, walk: func(each func(*entry) error) error {
			for m, err := range b.Messages() {
				if err != nil {
					return err
				}
				if err := each(emlxEntry(m, bundleFolder(m.Path))); err != nil {
					return err
				}
			}
			return nil
		}}, nil
	case sniff.MaildirFolder, sniff.MaildirRoot:
		s, err := maildir.OpenStore(path)
		if err != nil {
			return nil, err
		}
		return &source{format: "maildir", store: true, walk: func(each func(*entry) error) error {
			for m, err := range s.Messages() {
				if err != nil {
					return err
				}
				e := &entry{raw: m.Open, flags: m.Flags, received: m.Modified}
				// Maildir++ nests folders with dots in their names.
				if m.FolderName != "" {
					e.folder = strings.Split(m.FolderName, ".")
				}
				if it, err := m.Item(mimeOptions()...); err != nil {
					e.err = err
				} else {
					e.item = it
				}
				if err := each(e); err != nil {
					return err
				}
			}
			return nil
		}}, nil
	case sniff.DBXStore:
		s, err := dbx.NewStore(fsys)
		if err != nil {
			return nil, err
		}
		return &source{format: "dbx", store: true, walk: func(each func(*entry) error) error {
			for m, err := range s.Messages() {
				if err != nil {
					return err
				}
				if err := each(dbxEntry(m)); err != nil {
					return err
				}
			}
			return nil
		}}, nil
	}
	return nil, errUnknown
}

// bundleFolder names the mailboxes in the path of a message of a bundle: the
// directories that end in ".mbox".
func bundleFolder(path string) []string {
	var folder []string
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if name, ok := strings.CutSuffix(part, ".mbox"); ok {
			folder = append(folder, name)
		}
	}
	return folder
}

// walkTree gives every file and store below a directory that is not a store
// itself, in name order. Links are not followed.
func walkTree(root string, each func(path string, folder []string, s *source, err error) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return each(path, nil, nil, err)
		}
		var folder []string
		if rel, e := filepath.Rel(root, path); e == nil && rel != "." {
			folder = strings.Split(filepath.ToSlash(rel), "/")
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			s, err := openDirectory(path)
			if errors.Is(err, errUnknown) {
				return nil
			}
			if err := each(path, folder, s, err); err != nil {
				return err
			}
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		s, err := openSource(path)
		if len(folder) > 0 {
			folder = folder[:len(folder)-1]
		}
		return each(path, folder, s, err)
	})
}

// openTree is openSource that also accepts a directory of loose files and
// stores, each in the folder its place in the tree gives it.
func openTree(path string) (*source, error) {
	s, err := openSource(path)
	if !errors.Is(err, errUnknown) {
		return s, err
	}
	if info, e := os.Stat(path); e != nil || !info.IsDir() {
		return nil, err
	}
	return &source{format: "directory", store: true, walk: func(each func(*entry) error) error {
		return walkTree(path, func(file string, folder []string, s *source, err error) error {
			if err != nil {
				return each(&entry{folder: folder, err: fmt.Errorf("%s: %w", file, err)})
			}
			defer s.shut()
			// A store adds its own name to the path of its folders.
			if s.store {
				if info, e := os.Stat(file); e == nil && !info.IsDir() {
					name := filepath.Base(file)
					folder = append(folder, strings.TrimSuffix(name, filepath.Ext(name)))
				}
			}
			return s.walk(func(e *entry) error {
				e.folder = append(append([]string(nil), folder...), e.folder...)
				return each(e)
			})
		})
	}}, nil
}

func (s *source) shut() {
	if s.close != nil {
		s.close()
	}
}
