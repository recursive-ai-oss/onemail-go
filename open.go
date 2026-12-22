package onemail

import (
	"bytes"
	"io"
	"iter"
	"os"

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

// ErrUnsupportedFormat reports a format a call cannot read or write. The error
// that matches it is a [*FormatError]. It is [item.ErrUnsupportedFormat].
var ErrUnsupportedFormat = item.ErrUnsupportedFormat

// FormatError names the format that was refused; it is [item.FormatError].
type FormatError = item.FormatError

type openConfig struct {
	mime []eml.Option
	mbox []mbox.Option
}

// OpenOption passes options on to the reader that [Open] or [OpenFile] uses.
type OpenOption func(*openConfig)

// WithMIMEOptions passes options to the MIME reader, for messages read from
// EML, mbox, Maildir, Apple Mail and Outlook Express. eml.WithUnpacker(nil)
// shows TNEF parts as the files they are.
func WithMIMEOptions(opts ...eml.Option) OpenOption {
	return func(c *openConfig) { c.mime = append(c.mime, opts...) }
}

// WithMboxOptions passes options to the mbox reader.
func WithMboxOptions(opts ...mbox.Option) OpenOption {
	return func(c *openConfig) { c.mbox = append(c.mbox, opts...) }
}

// Parse reads one message held in data: a MIME message, an Outlook message
// file or template, a TNEF stream or an Apple Mail .emlx file. Bytes of no
// recognised format are read as a MIME message. The item reads from data, which
// must not change while it is in use.
//
// Here and in [Open] and [OpenFile], a TNEF part of a MIME message is shown by
// what it holds (see [convert.UnpackTNEF]); the message itself is unchanged.
//
// A store, such as an mbox or a PST, gives a [*FormatError]: use [Open].
func Parse(data []byte) (item.Item, error) {
	switch f := sniff.Bytes(data); f {
	case item.FormatEML, sniff.Unknown:
		return asItem(eml.Parse(data, config(nil).mime...))
	case item.FormatMSG, item.FormatTNEF, item.FormatEMLX:
		return single(f, bytes.NewReader(data), int64(len(data)), config(nil))
	default:
		return nil, unreadable(f, bytes.NewReader(data), int64(len(data)))
	}
}

// asItem keeps a failed read from giving a non-nil interface.
func asItem[T item.Item](v T, err error) (item.Item, error) {
	if err != nil {
		return nil, err
	}
	return v, nil
}

// unreadable is the error for input that is not opened. A damaged message file
// is recognised only as a compound file, so the error carries what the message
// reader makes of it.
func unreadable(f item.Format, r io.ReaderAt, size int64) error {
	e := &FormatError{Format: f}
	if f == sniff.CompoundFile {
		_, e.Err = msg.NewFile(r, size)
	}
	return e
}

// single reads a format that holds one message.
func single(f item.Format, r io.ReaderAt, size int64, c openConfig) (item.Item, error) {
	switch f {
	case item.FormatMSG, item.FormatOFT:
		file, err := msg.NewFile(r, size)
		if err != nil {
			return nil, err
		}
		return file.Message(), nil
	case item.FormatTNEF:
		file, err := tnef.NewFile(r, size)
		if err != nil {
			return nil, err
		}
		return file.Message(), nil
	case item.FormatEMLX:
		m, err := emlx.NewFile(r, size)
		if err != nil {
			return nil, err
		}
		return asItem(m.Item(c.mime...))
	}
	return asItem(eml.ParseReaderAt(r, size, c.mime...))
}

// Source is an opened file or directory that holds mail. It is not safe for
// concurrent use.
type Source struct {
	format  item.Format
	store   bool
	items   iter.Seq2[item.Item, error]
	defects func() []item.Defect
	closer  io.Closer
}

// Format says what was recognised. For a directory it names the layout:
// [sniff.MaildirFolder], [sniff.MaildirRoot], [sniff.AppleMailBundle] or
// [sniff.DBXStore]. The Provenance of each item in it names the format of the
// messages instead: maildir, emlx or dbx.
func (s *Source) Format() item.Format { return s.format }

// IsStore reports a source that can hold any number of items, as a mailbox
// does, rather than one message.
func (s *Source) IsStore() bool { return s.store }

// Items lists what the source holds, folder by folder in the format's order;
// each item's Provenance says where it is. Search folders and associated
// messages of a PST are passed over. An error ends the sequence. Items are read
// as they are asked for and are usable until [Source.Close]. After that, what an
// item had already read into memory may still be answered and the rest fails, so
// copy what is needed before closing.
func (s *Source) Items() iter.Seq2[item.Item, error] { return s.items }

// Defects returns what was repaired or left out of the store itself; an item
// has its own. The list may grow while Items runs.
func (s *Source) Defects() []item.Defect {
	if s.defects == nil {
		return nil
	}
	return s.defects()
}

// Close releases what [OpenFile] opened. A reader given to [Open] stays the
// caller's.
func (s *Source) Close() error {
	if s.closer == nil {
		return nil
	}
	return s.closer.Close()
}

// OpenFile opens the file or directory at name. A directory may be a Maildir,
// an Apple Mail bundle or a folder of Outlook Express files. A file's format is
// told by its content, and by its name only when the content says nothing.
// Anything else gives a [*FormatError].
func OpenFile(name string, opts ...OpenOption) (*Source, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.IsDir() {
		f.Close()
		return openDir(name, config(opts))
	}
	format, err := sniff.ReaderAt(f, info.Size())
	if format == sniff.Unknown {
		format = sniff.ByName(name)
	}
	var s *Source
	if err == nil {
		s, err = open(format, f, info.Size(), config(opts))
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	s.closer = f
	return s, nil
}

// Open opens the file of size bytes read through r, telling its format by its
// content. r must stay usable while the source and its items are. It fails as
// [OpenFile] does.
func Open(r io.ReaderAt, size int64, opts ...OpenOption) (*Source, error) {
	format, err := sniff.ReaderAt(r, size)
	if err != nil {
		return nil, err
	}
	return open(format, r, size, config(opts))
}

// config is the readers' options: a TNEF part is shown by what it holds,
// unless the caller says otherwise.
func config(opts []OpenOption) openConfig {
	c := openConfig{mime: []eml.Option{eml.WithUnpacker(convert.UnpackTNEF)}}
	for _, o := range opts {
		o(&c)
	}
	return c
}

func open(format item.Format, r io.ReaderAt, size int64, c openConfig) (*Source, error) {
	s := &Source{format: format, store: true}
	switch format {
	case item.FormatEML, item.FormatMSG, item.FormatOFT, item.FormatTNEF, item.FormatEMLX:
		it, err := single(format, r, size, c)
		if err != nil {
			return nil, err
		}
		s.store = false
		s.items = func(yield func(item.Item, error) bool) { yield(it, nil) }
	case item.FormatMbox:
		file := mbox.NewFile(r, size, c.mbox...)
		s.items = converted(file.Messages(), func(m *mbox.Message) (item.Item, error) { return asItem(m.Item(c.mime...)) })
		s.defects = file.Defects
	case item.FormatPST, item.FormatOST:
		file, err := pst.NewFile(r, size)
		if err != nil {
			return nil, err
		}
		s.items = converted(file.Messages(), func(m *pst.Message) (item.Item, error) { return m, nil })
		s.defects = file.Defects
	case item.FormatOLM:
		file, err := olm.NewFile(r, size)
		if err != nil {
			return nil, err
		}
		s.items = converted(file.Messages(), func(m *olm.Item) (item.Item, error) { return m, nil })
		s.defects = file.Defects
	case item.FormatDBX:
		file, err := dbx.NewFile(r, size)
		if err != nil {
			return nil, err
		}
		s.items = converted(file.Messages(), func(m *dbx.Message) (item.Item, error) { return asItem(m.Item(c.mime...)) })
		s.defects = file.Defects
	default:
		return nil, unreadable(format, r, size)
	}
	return s, nil
}

func openDir(name string, c openConfig) (*Source, error) {
	format, err := sniff.FS(os.DirFS(name))
	if err != nil {
		return nil, err
	}
	s := &Source{format: format, store: true}
	switch format {
	case sniff.MaildirFolder, sniff.MaildirRoot:
		store, err := maildir.OpenStore(name)
		if err != nil {
			return nil, err
		}
		s.items = converted(store.Messages(), func(m *maildir.Message) (item.Item, error) { return asItem(m.Item(c.mime...)) })
		s.defects = store.Defects
	case sniff.AppleMailBundle:
		bundle, err := emlx.OpenStore(name)
		if err != nil {
			return nil, err
		}
		s.items = converted(bundle.Messages(), func(m *emlx.Message) (item.Item, error) { return asItem(m.Item(c.mime...)) })
	case sniff.DBXStore:
		store, err := dbx.OpenStore(name)
		if err != nil {
			return nil, err
		}
		s.items = converted(store.Messages(), func(m *dbx.Message) (item.Item, error) { return asItem(m.Item(c.mime...)) })
		s.defects = store.Defects
	default:
		return nil, &FormatError{Format: format}
	}
	return s, nil
}

// converted lists a store's messages as items, ending at the first error.
func converted[T any](messages iter.Seq2[T, error], read func(T) (item.Item, error)) iter.Seq2[item.Item, error] {
	return func(yield func(item.Item, error) bool) {
		for m, err := range messages {
			var it item.Item
			if err == nil {
				it, err = read(m)
			}
			if !yield(it, err) || err != nil {
				return
			}
		}
	}
}
