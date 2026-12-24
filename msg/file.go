package msg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// File is an open message file. It is safe for concurrent use only as far as
// its [mapi.Message] is: after everything wanted has been read.
type File struct {
	message   *mapi.Message
	decoder   *decoder
	closer    io.Closer
	size      int64
	template  bool
	recovered bool
}

// Detect reports whether r holds a message file: a sound compound file whose
// root has a property stream. It does not look at the name of the file.
func Detect(r io.ReaderAt, size int64) bool {
	c, err := cfb.NewReader(r, size, cfbOptions(context.Background(), config{})...)
	if err != nil {
		return false
	}
	_, ok := stream(c.Root(), propertiesName)
	return ok
}

// readWhole is the largest file Open reads into memory at once.
const readWhole = 4 << 20

// Open opens the message file at path. A file of up to 4 MiB is read whole and
// closed at once; a larger one is read as it is used. Close releases it.
func Open(path string, opts ...Option) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		if size := info.Size(); info.Mode().IsRegular() && size <= readWhole {
			// The container is read in many small pieces: a message of the
			// usual size is cheaper to take in one.
			data := make([]byte, size)
			if _, err = f.ReadAt(data, 0); err == nil {
				f.Close()
				return Parse(data, opts...)
			}
			f.Close()
			return nil, err
		}
		var out *File
		if out, err = NewFile(f, info.Size(), opts...); err == nil {
			out.closer = f
			return out, nil
		}
	}
	f.Close()
	return nil, err
}

// Parse reads a message file held in memory. b must not change while the
// message or anything read from it is in use.
func Parse(b []byte, opts ...Option) (*File, error) {
	return NewFile(bytes.NewReader(b), int64(len(b)), opts...)
}

// NewFile reads the message file held in the first size bytes of r, which must
// stay usable while the message is. The default limits are those of
// [DefaultLimits]. It returns a [*FormatError], which matches [ErrFormat], for
// input that is not a message file; a [*item.LimitError] when the container
// has more entries than can be read; and otherwise the error of r.
func NewFile(r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	return NewFileContext(context.Background(), r, size, opts...)
}

// NewFileContext is [NewFile], stopping with the error of ctx when ctx is done
// while the container is being read.
func NewFileContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	c := newConfig(opts)
	if !c.recovery && !cfb.Probe(r, size) {
		// A read that fails is the reader's error, not a verdict on the file.
		var b [8]byte
		if _, err := r.ReadAt(b[:max(min(size, 8), 0)], 0); err != nil && err != io.EOF {
			return nil, err
		}
		return nil, &FormatError{Code: DefectNotCompoundFile}
	}
	container, err := cfb.NewReader(r, size, cfbOptions(ctx, c)...)
	// A search cut short gives what it found along with the limit error. That
	// is read as a damaged file, however little it holds.
	cut := c.recovery && container != nil && errors.Is(err, cfb.ErrLimit)
	if cut {
		err = nil
	}
	switch {
	case errors.Is(err, cfb.ErrLimit):
		var limit *cfb.LimitError
		out := &item.LimitError{Limit: "compound file"}
		if errors.As(err, &limit) {
			out = &item.LimitError{Limit: "compound file " + limit.Limit, Max: limit.Max}
		}
		return nil, out
	case errors.Is(err, cfb.ErrFormat) && !cfb.Probe(r, size):
		return nil, &FormatError{Code: DefectNotCompoundFile, Err: err}
	case errors.Is(err, cfb.ErrFormat):
		return nil, &FormatError{Code: DefectCompoundFileInvalid, Err: err}
	case err != nil:
		return nil, err
	}
	root := container.Root()
	if _, ok := stream(root, propertiesName); !ok && !cut {
		return nil, &FormatError{Code: DefectNotMessage}
	}
	f := &File{size: size, template: mapi.GUID(root.CLSID) == templateClassID}
	f.decoder = &decoder{config: c}
	damage := container.Damage()
	f.recovered = len(damage) > 0
	format := item.FormatMSG
	if f.template {
		format = item.FormatOFT
	}
	provenance := item.Provenance{Format: format, Offset: 0, Length: size, Index: -1}
	if f.recovered {
		// What the damage took cannot be told, so the message is never
		// taken to be whole.
		provenance.Recovery = &item.Recovery{Status: item.RecoveredPartial,
			Reason: "read from a damaged compound file; content may be missing"}
		for _, d := range damage {
			provenance.Recovery.Defects = append(provenance.Recovery.Defects, damageDefect(d))
		}
	}
	f.message, err = f.decoder.top(root, provenance)
	if err != nil {
		return nil, err
	}
	if f.recovered {
		f.decoder.add(&f.message.Object, item.Defect{Family: mapi.Family, Code: DefectCompoundFileRecovered})
		for _, d := range damage {
			f.decoder.add(&f.message.Object, damageDefect(d))
		}
	}
	return f, nil
}

// damageDefect is one record of what container recovery found.
func damageDefect(d cfb.Damage) item.Defect {
	code := DefectCompoundFileDamage
	if d.Kind == cfb.SearchCut {
		code = DefectRecoverySearchCut
	}
	return item.Defect{Family: mapi.Family, Code: code, Offset: d.Offset, File: d.Name}
}

// Message returns the item the file holds.
func (f *File) Message() *mapi.Message { return f.message }

// Size returns the length of the file in bytes.
func (f *File) Size() int64 { return f.size }

// Template reports whether the file has the class of an Outlook template.
func (f *File) Template() bool { return f.template }

// Recovered reports whether the container was damaged and read by recovery.
func (f *File) Recovered() bool { return f.recovered }

// Unicode reports what the top-level PidTagStoreSupportMask says about the
// file's strings; stated is false when there is none.
func (f *File) Unicode() (unicode, stated bool) { return f.decoder.unicode, f.decoder.stated }

// Defects reads every recipient, attachment and embedded message and returns
// what was found wrong with the file and the model, at most
// [Limits.MaxDefects] of them.
func (f *File) Defects() []item.Defect {
	out := f.message.Defects()
	// The model's own cut marker is not a defect found.
	if n := len(out); n > 0 && out[n-1].Code == item.DefectLimitExceeded {
		out = out[:n-1]
		f.decoder.cut = true
	}
	limit := f.decoder.limits.MaxDefects
	over := max(len(out)-limit, 0)
	f.decoder.overflow = over
	if over > 0 || f.decoder.dropped > 0 || f.decoder.cut {
		out = append(out[:len(out)-over:len(out)-over],
			item.Defect{Family: mapi.Family, Code: item.DefectLimitExceeded, Offset: -1})
	}
	return out
}

// DroppedDefects returns the number of defects [File.Defects] found and did not
// keep. It is complete once Defects has been called.
func (f *File) DroppedDefects() int { return f.decoder.dropped + f.decoder.overflow }

// Close releases a file opened by [Open]. Of a file over 4 MiB, what was not
// read by then cannot be: reading content and listing attachments return an
// error matching fs.ErrClosed, and accessors that cannot return an error,
// such as the subject, report the value as absent. A smaller file is held in
// memory and stays readable.
func (f *File) Close() error {
	if f.closer == nil {
		return nil
	}
	return f.closer.Close()
}

// The most storages on a path that can be read, and written.
const maxNameDepth = 1024

// cfbOptions lets the container hold what the message limits allow. Stream
// sizes need no bound of their own: no two streams share a sector, so together
// they are never more than the file.
func cfbOptions(ctx context.Context, c config) []cfb.ReaderOption {
	opts := []cfb.ReaderOption{
		cfb.WithLimits(cfb.Limits{MaxEntries: 1 << 20, MaxTotalSize: -1,
			MaxNameDepth: maxNameDepth, MaxNameLength: 1 << 16}),
		cfb.WithMaxDirectoryEntries(1 << 21),
	}
	if c.recovery {
		opts = append(opts, cfb.WithRecovery(), cfb.WithMaxRecoveryBytes(c.limits.MaxRecoveryBytes))
	}
	return opts
}

func stream(storage *cfb.Entry, name string) (*cfb.Entry, bool) {
	e, ok := storage.Child(name)
	if !ok || e.IsDir() {
		return nil, false
	}
	return e, true
}
