package msg

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// Write writes m as a message file. By default strings are Unicode and what
// Outlook needs is added ([WithoutRequiredProperties] turns that off), within
// the limits of [DefaultWriteLimits]. m is not modified. Lazily read values are
// read as they are written, so their source must stay open.
//
// The findings say what was changed or left out. A model that cannot be
// written gives a [*WriteError] before the first byte; other errors are those
// of reading m or writing to w.
func Write(w io.Writer, m *mapi.Message, opts ...WriteOption) (item.LossReport, error) {
	return WriteContext(context.Background(), w, m, opts...)
}

// WriteContext is [Write], stopping with the error of ctx when ctx is done.
func WriteContext(ctx context.Context, w io.Writer, m *mapi.Message, opts ...WriteOption) (item.LossReport, error) {
	p, err := plan(ctx, w, m, newWriteConfig(opts))
	if err != nil {
		return p.findings, err
	}
	return p.findings, p.out.CloseContext(ctx)
}

// Check does everything [Write] does short of writing: it returns the same
// findings and refusals.
func Check(m *mapi.Message, opts ...WriteOption) (item.LossReport, error) {
	p, err := plan(context.Background(), io.Discard, m, newWriteConfig(opts))
	return p.findings, err
}

// WriteFile writes m to path. The file is made under another name beside it and
// moved into place when complete, so a refusal or a failure leaves path as it
// was.
func WriteFile(path string, m *mapi.Message, opts ...WriteOption) (item.LossReport, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".msg-*")
	if err != nil {
		return nil, err
	}
	findings, err := Write(f, m, opts...)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return findings, err
}

// The most storages and streams a written file has: what the reader takes.
const maxEntries = 1 << 20

// The most findings kept; a refusal is always kept.
const maxFindings = 10_000

type planner struct {
	writeConfig
	ctx      context.Context
	out      *cfb.Writer
	findings item.LossReport
	refusal  *item.Loss
	names    map[mapi.PropertyName]int
	order    []mapi.PropertyName
	total    int64
	entries  int
	// embedded counts the attached messages planned.
	embedded int
	encoder  func(string) ([]byte, int)
	// unicode is what the store support mask of the file is to say.
	unicode bool
	// emit receives each stream instead of out, for Streams.
	emit func(storage []string, name string, data []byte, content item.Content)
}

var (
	errStop      = errors.New("msg: stop")
	errNoMessage = errors.New("msg: no message")
	errNoID      = errors.New("msg: a named property has no ID to keep")
)

// stored reports that properties are encoded just as they are.
func (p *planner) stored() bool { return p.emit != nil }

func (p *planner) find(code item.Code, location, property string) {
	f := loss(code, location, property)
	if refuses(code) && p.refusal == nil {
		p.refusal = &f
	}
	p.note(f)
}

func (p *planner) note(f item.Loss) {
	if len(p.findings) < maxFindings || refuses(f.Code) && len(p.findings) < 2*maxFindings {
		p.findings = append(p.findings, f)
	}
}

// count charges entries of the file, and stops planning past the most.
func (p *planner) count(n int) error {
	if p.entries += n; p.entries > maxEntries {
		p.find(CodeTooManyEntries, "", "")
		return errStop
	}
	return p.ctx.Err()
}

// size charges the bytes of one value.
func (p *planner) size(n int64, location, property string) {
	if n > p.limits.MaxValueBytes {
		p.find(CodeValueTooLarge, location, property)
	}
	before := p.total
	p.total += n
	if before <= p.limits.MaxTotalBytes && p.total > p.limits.MaxTotalBytes {
		p.find(CodeTotalTooLarge, location, property)
	}
}

// target is a storage being written.
type target struct {
	storage *cfb.StorageWriter
	path    []string
}

func (t target) child(name string, class mapi.GUID) (target, error) {
	out := target{path: append(t.path[:len(t.path):len(t.path)], name)}
	if t.storage == nil {
		return out, nil
	}
	s, err := t.storage.CreateStorage(name, cfb.Metadata{CLSID: cfb.CLSID(class)})
	out.storage = s
	return out, err
}

// add puts a stream in a storage, from memory or from content.
func (p *planner) add(t target, name string, data []byte, content item.Content) error {
	if err := p.count(1); err != nil {
		return err
	}
	if p.emit != nil {
		p.emit(t.path, name, data, content)
		return nil
	}
	// Nothing of a refused file is kept.
	if p.refusal != nil {
		return nil
	}
	if content == nil {
		return t.storage.Add(name, data)
	}
	n, err := content.Size()
	if err != nil {
		return err
	}
	return t.storage.AddReaderAt(name, &contentReader{content: content, size: n}, n)
}

// pending is an embedded message yet to be written.
type pending struct {
	m        *mapi.Message
	at       target
	depth    int
	location string
	// up is the message this one is attached to.
	up *pending
}

// maxEmbedded is the most messages written inside one message: several
// attached at each level would otherwise grow with the power of the depth.
const maxEmbedded = 10_000

// within reports that m is the message at, or one that holds it.
func within(at *pending, m *mapi.Message) bool {
	for ; at != nil; at = at.up {
		if at.m == m {
			return true
		}
	}
	return false
}

func plan(ctx context.Context, w io.Writer, m *mapi.Message, c writeConfig) (*planner, error) {
	p := &planner{writeConfig: c, ctx: ctx, names: map[mapi.PropertyName]int{}}
	if m == nil {
		return p, errNoMessage
	}
	if err := m.Stale(); err != nil {
		return p, err
	}
	if c.strings == StringsANSI {
		e, ok := codePage(c.codePage)
		if !ok {
			p.find(CodeUnsupportedCodePage, "", "")
			return p, p.refused()
		}
		p.encoder = e
	}
	// A version 3 file, which more programs read, ends short of 2 GiB. The total
	// is only known at the end, so a limit that allows more takes version 4.
	version := 3
	if c.limits.MaxTotalBytes > 3<<29 {
		version = 4
	}
	p.out = cfb.NewWriter(w, cfb.WithVersion(version), cfb.WithLenientNames(),
		cfb.WithWriterMaxDirectoryEntries(maxEntries+1), cfb.WithMaxBufferedSize(-1))
	root := target{storage: p.out.Root()}
	class := messageClassID
	if c.template {
		class = templateClassID
	}
	err := p.stringKind(m)
	if err == nil {
		err = root.storage.SetMetadata(cfb.Metadata{CLSID: cfb.CLSID(class)})
	}
	if err == nil {
		err = p.messages(pending{m: m, at: root})
	}
	if err == nil {
		err = p.writeNames(root)
	}
	if errors.Is(err, errStop) {
		err = nil
	}
	if err == nil {
		err = p.refused()
	}
	return p, err
}

// stringKind decides what the file says its strings are.
func (p *planner) stringKind(m *mapi.Message) error {
	p.unicode = p.strings != StringsANSI
	if p.strings != StringsAsGiven {
		return nil
	}
	recipients, err := m.RecipientTable()
	if err != nil {
		return err
	}
	attachments, err := m.AttachmentTable()
	if err != nil {
		return err
	}
	narrow, wide := stringTypes(m, recipients, attachments)
	p.unicode = wide || !narrow
	return nil
}

func (p *planner) refused() error {
	if p.refusal == nil {
		return nil
	}
	return &WriteError{Losses: p.findings, cause: *p.refusal}
}

// messages writes a message and, without recursion, those embedded in it.
func (p *planner) messages(top pending) error {
	stack := []pending{top}
	for len(stack) > 0 {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		inner, err := p.message(next)
		if err != nil {
			return err
		}
		for i := len(inner) - 1; i >= 0; i-- {
			stack = append(stack, inner[i])
		}
	}
	return nil
}

func (p *planner) message(at pending) (inner []pending, err error) {
	recipients, err := at.m.RecipientTable()
	if err != nil {
		return nil, err
	}
	attachments, err := at.m.AttachmentTable()
	if err != nil {
		return nil, err
	}
	if at.m.RecipientsIncomplete() {
		p.find(mapi.DefectRecipientsIncomplete, at.location, "")
	}
	if len(recipients) > p.limits.MaxRecipients {
		p.find(CodeTooManyRecipients, at.location, "")
		recipients = nil
	}
	if len(attachments) > p.limits.MaxAttachments {
		p.find(CodeTooManyAttachments, at.location, "")
		attachments = nil
	}
	kind, header := embeddedKind, make([]byte, embeddedHeader)
	if at.depth == 0 {
		kind, header = topKind, make([]byte, topHeader)
	}
	for i, n := range []int{len(recipients), len(attachments), len(recipients), len(attachments)} {
		binary.LittleEndian.PutUint32(header[8+4*i:], uint32(n))
	}
	if err := p.write(at.at, &at.m.Object, kind, 0, header, held{attachments: len(attachments) > 0}, at.location); err != nil {
		return nil, err
	}
	for i, r := range recipients {
		where := location(at.location, "recipient", i)
		t, err := p.storage(at.at, recipientPrefix+hex8(uint32(i)), mapi.GUID{})
		if err != nil {
			return nil, err
		}
		if err := p.write(t, &r.Object, recipientKind, i, make([]byte, objectHeader), held{}, where); err != nil {
			return nil, err
		}
	}
	for i, a := range attachments {
		where := location(at.location, "attachment", i)
		t, err := p.storage(at.at, attachmentPrefix+hex8(uint32(i)), mapi.GUID{})
		if err != nil {
			return nil, err
		}
		var embedded *mapi.Message
		if a.HasMessage() {
			if embedded, err = a.Message(); err != nil {
				return nil, err
			}
		}
		holds := held{message: embedded != nil, storage: a.Storage != nil}
		if err := p.write(t, &a.Object, attachmentKind, i, make([]byte, objectHeader), holds, where); err != nil {
			return nil, err
		}
		switch d := a.Data(); {
		case a.Missing:
			f := loss(CodeAttachmentIncomplete, where, "PidTagAttachDataBinary")
			f.Kind = item.LossDropped
			p.note(f)
		case d != nil && item.Incomplete(d):
			p.find(CodeAttachmentIncomplete, where, "PidTagAttachDataBinary")
		}
		switch {
		// A message attached to itself would go down for ever.
		case embedded != nil && (at.depth >= p.limits.MaxDepth || p.embedded >= maxEmbedded || within(&at, embedded)):
			p.find(CodeEmbeddingTooDeep, where, "")
		case embedded != nil:
			p.embedded++
			child, err := p.storage(t, valueName(objectTag), mapi.GUID{})
			if err != nil {
				return nil, err
			}
			inner = append(inner, pending{embedded, child, at.depth + 1, where, &at})
		case a.Storage != nil:
			if err := p.attached(t, a.Storage, where); err != nil {
				return nil, err
			}
		}
	}
	// A limit left part of the message out when it was read; reading its
	// parts may be what found that.
	if slices.ContainsFunc(at.m.Defects(), func(d item.Defect) bool { return d.Code == DefectLimitReached }) {
		p.find(DefectLimitReached, at.location, "")
	}
	return inner, nil
}

func (p *planner) write(t target, o *mapi.Object, kind objectKind, index int, header []byte, holds held, where string) error {
	props, err := p.prepare(o, kind, index, where, holds)
	if err != nil {
		return err
	}
	return p.object(t, header, props, holds, where)
}

func (p *planner) storage(in target, name string, class mapi.GUID) (target, error) {
	if err := p.count(1); err != nil {
		return target{}, err
	}
	return in.child(name, class)
}

// attached writes an attached storage entry by entry.
func (p *planner) attached(in target, s *mapi.Storage, where string) error {
	top, err := p.storage(in, valueName(objectTag), s.ClassID)
	if err != nil {
		return err
	}
	for _, e := range s.Entries {
		if len(e.Path) == 0 {
			continue
		}
		if len(e.Path) > maxWriteDepth {
			p.find(CodeStorageEntryDropped, where, "")
			continue
		}
		if err := p.count(1); err != nil {
			return err
		}
		t := top
		parents, name := e.Path[:len(e.Path)-1], e.Path[len(e.Path)-1]
		if t.storage != nil {
			if t.storage, err = t.storage.At(parents...); err == nil {
				switch {
				case e.IsStorage:
					_, err = t.storage.CreateStorage(name, cfb.Metadata{CLSID: cfb.CLSID(e.ClassID)})
				case e.Content == nil:
					err = t.storage.Add(name, nil)
				default:
					var n int64
					if n, err = e.Content.Size(); err != nil {
						return err
					}
					p.size(n, where, "")
					err = t.storage.AddReaderAt(name, &contentReader{content: e.Content, size: n}, n)
				}
			}
			if errors.Is(err, fs.ErrInvalid) || errors.Is(err, fs.ErrExist) {
				p.find(CodeStorageEntryDropped, where, "")
				err = nil
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// writeNames writes the named property mapping (MS-OXMSG section 2.2.3).
func (p *planner) writeNames(root target) error {
	t, err := p.storage(root, namesName, mapi.GUID{})
	if err != nil {
		return err
	}
	var guids, entries, strings []byte
	sets := map[mapi.GUID]int{}
	buckets := map[uint32][]byte{}
	for i, name := range p.order {
		g := 1
		switch name.Set {
		case mapi.PSMapi:
		case mapi.PSPublicStrings:
			g = 2
		default:
			n, ok := sets[name.Set]
			if !ok {
				n = 3 + len(sets)
				sets[name.Set] = n
				guids = append(guids, name.Set[:]...)
			}
			g = n
		}
		ident, key, kind := name.LID, name.LID, 0
		if name.Name != "" {
			raw := utf16Bytes(name.Name)
			ident, kind = uint32(len(strings)), 1
			strings = binary.LittleEndian.AppendUint32(strings, uint32(len(raw)))
			strings = append(strings, raw...)
			strings = append(strings, make([]byte, -len(raw)&3)...)
			// Outlook takes the key over the lower-cased name in this set.
			if name.Set == mapi.PSInternetHeaders {
				raw = utf16Bytes(lowerASCII(name.Name))
			}
			// CRC-32 without the initial and final complement, as in Outlook's files.
			key = crc32.Update(0xFFFFFFFF, crc32.IEEETable, raw) ^ 0xFFFFFFFF
		}
		half := uint16(g<<1 | kind)
		entry := binary.LittleEndian.AppendUint32(nil, ident)
		entry = binary.LittleEndian.AppendUint16(entry, half)
		entry = binary.LittleEndian.AppendUint16(entry, uint16(i))
		entries = append(entries, entry...)
		bucket := 0x1000 + (key^uint32(half))%0x1F
		binary.LittleEndian.PutUint32(entry, key)
		buckets[bucket] = append(buckets[bucket], entry...)
	}
	for _, s := range []struct {
		tag  uint32
		data []byte
	}{{guidStreamTag, guids}, {entryStreamTag, entries}, {stringStreamTag, strings}} {
		if err := p.add(t, valueName(s.tag), s.data, nil); err != nil {
			return err
		}
	}
	// The writer orders names itself, so the order of this loop does not show.
	for bucket, data := range buckets {
		if err := p.add(t, valueName(bucket<<16|uint32(mapi.TypeBinary)), data, nil); err != nil {
			return err
		}
	}
	return nil
}

// contentReader reads content at offsets, which the compound file writer asks
// for from the start to the end; anything else opens it again.
type contentReader struct {
	content item.Content
	size    int64
	r       io.ReadCloser
	at      int64
}

func (c *contentReader) ReadAt(b []byte, off int64) (n int, err error) {
	if c.r == nil || off < c.at {
		c.close()
		if c.r, err = c.content.Open(); err != nil {
			return 0, err
		}
	}
	if off > c.at {
		skipped, err := io.CopyN(io.Discard, c.r, off-c.at)
		c.at += skipped
		if err != nil {
			return 0, err
		}
	}
	n, err = io.ReadFull(c.r, b)
	c.at += int64(n)
	if c.at >= c.size || err != nil {
		c.close()
	}
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	return n, err
}

func (c *contentReader) close() {
	if c.r != nil {
		c.r.Close()
		c.r = nil
	}
	c.at = 0
}

func utf16Bytes(s string) []byte {
	b, _ := unicodeEncoding.Encode(s)
	return b
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// terminated is a string followed by the NUL that ends it in an element stream.
type terminated struct {
	content item.Content
	nul     int
}

func (t terminated) Size() (int64, error) {
	n, err := t.content.Size()
	return n + int64(t.nul), err
}

func (t terminated) Open() (io.ReadCloser, error) {
	r, err := t.content.Open()
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.MultiReader(r, bytes.NewReader(make([]byte, t.nul))), r}, nil
}

// location names a part of a message in findings.
func location(path, what string, i int) string {
	s := what + " " + strconv.Itoa(i)
	if path != "" {
		s = path + "/" + s
	}
	return s
}
