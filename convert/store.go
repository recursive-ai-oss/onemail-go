package convert

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/mbox"
)

// The formats a store conversion writes: the mail stores (EML, mbox, Maildir
// and Apple Mail's EMLX) take messages and put appointments, tasks and contacts
// aside; MSG and PST take anything that has Outlook properties; TNEF likewise,
// one stream an item; the calendar and card formats take the items of their
// kind, one file each.
var targets = []item.Format{item.FormatEML, item.FormatMbox, item.FormatMaildir, item.FormatEMLX, item.FormatICS,
	item.FormatVCard, item.FormatJCal, item.FormatJCard, item.FormatXCal, item.FormatXCard, item.FormatTNEF,
	item.FormatMSG, item.FormatPST}

// checkTarget refuses a format that is not written.
func checkTarget(to item.Format) error {
	if slices.Contains(targets, to) {
		return nil
	}
	return unwritable(to)
}

func unwritable(to item.Format) error {
	return fmt.Errorf("%w: %w", ErrTarget, &item.FormatError{Format: to})
}

func mailStore(f item.Format) bool {
	return f == item.FormatEML || f == item.FormatMbox || f == item.FormatMaildir || f == item.FormatEMLX
}

func calendarForm(f item.Format) bool {
	return f == item.FormatICS || f == item.FormatJCal || f == item.FormatXCal
}

func cardForm(f item.Format) bool {
	return f == item.FormatVCard || f == item.FormatJCard || f == item.FormatXCard
}

// EntryKind is the sort of thing a [StoreEntry] holds.
type EntryKind uint8

// The kinds.
const (
	EntryMessage EntryKind = iota + 1
	EntryCalendar
	EntryContact
)

var entryKindNames = [...]string{"unknown", "message", "calendar", "contact"}

// String returns "message", "calendar" or "contact".
func (k EntryKind) String() string {
	if int(k) < len(entryKindNames) {
		return entryKindNames[k]
	}
	return entryKindNames[0]
}

// SkipReason says why an item was not written. It is empty for one that was.
type SkipReason string

// The reasons.
const (
	// The target holds only appointments and tasks.
	SkipNotCalendarItem SkipReason = "not-calendar-item"
	// The target holds only contacts.
	SkipNotContactItem SkipReason = "not-contact-item"
	// A mail store target, with [WithoutOtherItems].
	SkipOtherItems SkipReason = "other-items-skipped"
	// The item has no form as an Outlook item.
	SkipNotMAPIConvertible SkipReason = "not-mapi-convertible"
	// The item is not mail, and the target takes nothing it could be.
	SkipNotMail SkipReason = "not-mail"
	// The file or record could not be read or recognised.
	SkipUnreadable SkipReason = "unreadable"
	// The item was read but could not be converted or stored.
	SkipFailed SkipReason = "failed"
	// The item's date is outside [WithDateRange].
	SkipOutsideDates SkipReason = "outside-date-range"
)

// The codes of the losses a store conversion adds to those of the item
// conversions. Their family is [FamilyStore].
const (
	CodeFolderNameChanged    item.Code = "folder-name-changed"
	CodeFlagsNotCarried      item.Code = "flags-not-carried"
	CodeKeywordsNotCarried   item.Code = "keywords-not-carried"
	CodeKeywordsNormalized   item.Code = "keywords-normalized"
	CodeFlagsWrittenAsHeader item.Code = "flags-written-as-headers"
	CodeFolderFlattened      item.Code = "folder-flattened"
	CodeEnvelopeDateUnknown  item.Code = "envelope-date-unknown"
	CodeFinalLineEndingAdded item.Code = "final-line-ending-added"
	// CodeOtherLosses is the one total that stands for every kind of loss
	// past the bound of [WithMaxLossCodes].
	CodeOtherLosses item.Code = "other-losses"
)

// FamilyStore is the family of losses of what a mail store keeps about a
// message: its folder, flags and keywords.
const FamilyStore item.Family = "store"

// Errors of store conversions.
var (
	// ErrSource reports a source that is not a store, a message file or a
	// directory of them.
	ErrSource = errors.New("convert: not a readable store")
	// ErrDestination reports a destination that already holds something, or
	// that overlaps the source. One that exists also matches fs.ErrExist.
	ErrDestination = errors.New("convert: destination cannot be used")
	// ErrTarget reports a format that is not written, the error then being a
	// *item.FormatError too, or one that cannot do what was asked.
	ErrTarget = errors.New("convert: unsupported target")
	// ErrSkipItem, wrapped by an error of [Sink.Write], skips the item and
	// lets the conversion go on. Any other error of a sink stops it.
	ErrSkipItem = errors.New("convert: item skipped")
)

// StoreEntry is one converted item on its way into a [Sink].
type StoreEntry struct {
	Kind EntryKind
	// Folder is the source folder, the names from the top down as the source
	// has them. They may hold any characters: a sink that makes names of them
	// must see to that.
	Folder []string
	// Extension is that of the content's form, with its dot, such as ".eml".
	Extension string
	Subject   string
	Sender    string
	Flags     item.Flags
	Keywords  []string
	// Received is when the message arrived, and Sent when it was sent; zero
	// when unknown.
	Received, Sent time.Time
	// Content is the item in the target's form, nil for [item.FormatPST], which is
	// written from Message. It can be opened only during [Sink.Write].
	Content item.Content
	// Item is the source item, nil when the source has no item view of it.
	Item item.Item
	// Message holds the Outlook properties for [item.FormatMSG], [item.FormatPST] and
	// [item.FormatTNEF].
	Message *mapi.Message
	// Losses is what the conversion could not carry. A sink adds its own.
	Losses item.LossReport

	classes []string // PST container classes of Folder, where the source has them
	ipm     bool     // Folder[0] is the source's subtree of user folders
}

func (e *StoreEntry) lose(name string, kind item.LossKind, code item.Code, reason string) {
	e.Losses = append(e.Losses, item.Loss{Family: FamilyStore, Name: name, Kind: kind, Code: code, Reason: reason})
}

// Sink is a destination of a store conversion. Those of [NewSink] never
// replace what is there.
type Sink interface {
	// Write adds an entry and says where it went: a path below the
	// destination with "/" separators, or "" when that says nothing.
	Write(ctx context.Context, e *StoreEntry) (location string, err error)
	// Commit completes the destination after the last entry. A destination
	// that is one file appears only now.
	Commit() error
	// Close releases the sink. Without a Commit, a destination that is one
	// file is not left behind.
	Close() error
}

// StoreResult is what became of one item, as given to [WithProgress].
type StoreResult struct {
	// Index is the item's place among those read, from 0.
	Index   int
	Folder  []string
	Subject string
	// Skipped is why the item was not written, "" when it was.
	Skipped SkipReason
	// Losses is what did not carry over for this item.
	Losses item.LossReport
	// Location is where the sink put it.
	Location string
	// Err is why an unreadable or failed item was skipped.
	Err error
}

// FolderCount counts the items of one folder.
type FolderCount struct{ Read, Written int }

// LossTotal is one kind of loss with the number of items it happened to.
type LossTotal struct {
	Family item.Family
	Code   item.Code
	Kind   item.LossKind
	Items  int
	// Example is the name of the property, header or element of the first
	// occurrence.
	Example string
}

// ItemError says why an item was skipped as unreadable or failed.
type ItemError struct {
	Index  int
	Folder []string
	Err    error
}

func (e ItemError) Error() string {
	return fmt.Sprintf("item %d in %q: %v", e.Index, strings.Join(e.Folder, "/"), e.Err)
}

// Unwrap returns the cause.
func (e ItemError) Unwrap() error { return e.Err }

// StoreReport is the outcome of a store conversion. Its size does not grow
// with the number of items: see [WithProgress] for them one by one.
type StoreReport struct {
	// Read is Written plus Skipped.
	Read, Written, Skipped int
	// WithContentLoss counts written items with a loss that is not
	// bookkeeping.
	WithContentLoss int
	SkippedBy       map[SkipReason]int
	// Folders counts by source folder, its names joined by "/".
	Folders map[string]FolderCount
	// Losses is the totals, the most frequent first.
	Losses []LossTotal
	// Errors lists the first items that were unreadable or failed, up to the
	// bound of [WithMaxErrors].
	Errors []ItemError
	// Defects is what was wrong with the source stores themselves, and what a
	// new PST had to add or change; an item a store is too damaged to list is
	// only here. At most 1,000 are kept.
	Defects []item.Defect
	// Complete is true when every item of the source was dealt with and the
	// destination was completed. It is false after an error or cancellation.
	Complete bool
}

type storeConfig struct {
	progress      func(StoreResult)
	folder        string
	from, to      time.Time
	skipOther     bool
	variant       mbox.Variant
	mboxCRLF      bool
	mime          []eml.Option
	maxErrors     int
	maxLossCodes  int
	compactLayout bool
	addToExisting bool
}

// WithProgress has a store conversion call report after each item, on the
// goroutine that converts.
func WithProgress(report func(StoreResult)) Option {
	return func(c *config) { c.store.progress = report }
}

// WithFolder restricts a store conversion to one folder and those below it.
// The path is folder names joined by "/", compared without regard to case.
// Items elsewhere are not read.
func WithFolder(path string) Option {
	return func(c *config) { c.store.folder = strings.Trim(path, "/") }
}

// WithDateRange restricts a store conversion to items whose date of arrival,
// or else of sending, is at or after from and before to. A zero time leaves
// that side open. Items outside, and those with no date, are counted as
// skipped with [SkipOutsideDates].
func WithDateRange(from, to time.Time) Option {
	return func(c *config) { c.store.from, c.store.to = from, to }
}

// WithoutOtherItems skips appointments, tasks and contacts on the way to a
// mail store. By default they are written as .ics and .vcf files under
// "_items" in the destination, or beside a destination that is one file.
func WithoutOtherItems() Option { return func(c *config) { c.store.skipOther = true } }

// WithMboxVariant sets the variant of mbox written. The default is
// [mbox.VariantMboxrd].
func WithMboxVariant(v mbox.Variant) Option { return func(c *config) { c.store.variant = v } }

// WithMboxCRLF ends mbox envelope lines and separators in CR LF. Message
// bytes are not changed.
func WithMboxCRLF() Option { return func(c *config) { c.store.mboxCRLF = true } }

// WithMIMEOptions gives the reader of the source's messages its options, such
// as limits.
func WithMIMEOptions(opts ...eml.Option) Option { return func(c *config) { c.store.mime = opts } }

// WithMaxErrors bounds [StoreReport.Errors]. Zero keeps the default, 100; a
// negative value removes the bound.
func WithMaxErrors(n int) Option { return func(c *config) { c.store.maxErrors = n } }

// WithMaxLossCodes bounds the kinds of loss totalled in [StoreReport.Losses];
// the rest share one row, [CodeOtherLosses]. Zero keeps the default, 10,000; a
// negative value removes the bound.
func WithMaxLossCodes(n int) Option { return func(c *config) { c.store.maxLossCodes = n } }

const maxStoreDefects = 1000

// Store converts the store, message file or directory at source into a new
// destination in the form of the target.
//
// The source may be a PST or OST, an OLM archive, an mbox, a Maildir, an Apple
// Mail bundle, a folder of Outlook Express files or one such file, a message
// (EML, EMLX, MSG, TNEF), a calendar or card file, or a directory holding any
// of these. Folders are kept where the target has them. A directory named
// "_items", where a conversion puts appointments and contacts aside, adds no
// folder of its own.
//
// The destination must not exist, or be an empty directory: nothing is ever
// overwritten. [WithAddToExisting] adds to a PST that is there. A PST is one file, and so is mbox when the destination's name
// has an extension; anything else is a directory.
//
// Items are read, converted and written one at a time, so memory does not grow
// with their number, apart from one directory's file names. An item that
// cannot be read, converted or held by the target is skipped and counted, and
// the conversion goes on. It stops on an error of the source as a whole, of
// the destination, or of ctx, which is checked between items. The report is
// then returned with the error, its Complete false; a destination that is one
// file is not left behind, and files already written into a directory are each
// whole.
func Store(ctx context.Context, source, destination string, to item.Format, opts ...Option) (StoreReport, error) {
	c := newConfig(opts)
	return c.run(ctx, source, to, destination, func() (Sink, error) { return c.newSink(destination, to) })
}

// StoreTo is [Store] into a sink of the caller's. It calls Commit when the
// conversion completes and leaves Close to the caller.
func StoreTo(ctx context.Context, source string, sink Sink, to item.Format, opts ...Option) (StoreReport, error) {
	c := newConfig(opts)
	return c.run(ctx, source, to, "", func() (Sink, error) { return keepOpen{sink}, nil })
}

type keepOpen struct{ Sink }

func (keepOpen) Close() error { return nil }

type run struct {
	c      *config
	ctx    context.Context
	to     item.Format
	sink   Sink
	report StoreReport
	totals map[[2]string]*LossTotal
	other  int
}

// stop ends the walk of a source, carrying an error past the readers.
type stop struct{ err error }

func (s stop) Error() string { return s.err.Error() }

func (c *config) run(ctx context.Context, source string, to item.Format, destination string, open func() (Sink, error)) (report StoreReport, err error) {
	r := &run{c: c, ctx: ctx, to: to, totals: map[[2]string]*LossTotal{},
		report: StoreReport{SkippedBy: map[SkipReason]int{}, Folders: map[string]FolderCount{}}}
	defer func() { report = r.finish() }()

	if err := checkTarget(to); err != nil {
		return report, err
	}
	src, err := c.openSource(source, to)
	if err != nil {
		return report, err
	}
	if destination != "" {
		if err := checkOverlap(source, destination); err != nil {
			return report, err
		}
	}
	sink, err := open()
	if err != nil {
		return report, err
	}
	r.sink = sink
	defer func() {
		if cerr := sink.Close(); err == nil && cerr != nil {
			err, r.report.Complete = cerr, false
		}
	}()

	if err := ctx.Err(); err != nil {
		return report, err
	}
	w := &walker{c: c, to: to, item: r.item, defects: r.defects}
	if f, ok := unwrapSink(sink).(folderSink); ok {
		w.folder = f.folder
	}
	if err := w.walk(src); err != nil {
		var s stop
		if errors.As(err, &s) {
			err = s.err
		}
		return report, err
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if err := sink.Commit(); err != nil {
		return report, err
	}
	switch p := unwrapSink(sink).(type) {
	case *pstSink:
		r.defects(p.b.Defects())
	case *appendSink:
		if p.ed != nil {
			r.defects(p.ed.Defects())
		}
	}
	r.report.Complete = true
	return report, nil
}

func unwrapSink(s Sink) Sink {
	if k, ok := s.(keepOpen); ok {
		return k.Sink
	}
	return s
}

func (r *run) defects(d []item.Defect) {
	n := min(len(d), maxStoreDefects-len(r.report.Defects))
	r.report.Defects = append(r.report.Defects, d[:n]...)
}

// inFolder reports whether a folder is at or below the one asked for.
func inFolder(folder []string, want string) bool {
	if want == "" {
		return true
	}
	// A name may itself hold "/", so the path is compared as text, ending
	// where a name does.
	all := strings.Join(folder, "/")
	for i := 0; i <= len(all); i++ {
		if (i == len(all) || all[i] == '/') && strings.EqualFold(all[:i], want) {
			return true
		}
	}
	return false
}

// item converts and writes one item of the source. It returns a stop error
// when the conversion cannot go on.
func (r *run) item(s *srcItem) error {
	if err := r.ctx.Err(); err != nil {
		return stop{err}
	}
	if !inFolder(s.folder, r.c.store.folder) {
		return nil
	}
	res := StoreResult{Index: r.report.Read, Folder: s.folder, Subject: s.subject()}
	var e *StoreEntry
	switch {
	case s.err != nil:
		res.Skipped, res.Err = SkipUnreadable, s.err
	case !r.c.inDates(s):
		res.Skipped = SkipOutsideDates
	default:
		var err error
		e, res.Skipped, err = r.c.encode(s, r.to)
		if err != nil {
			res.Skipped, res.Err = SkipFailed, err
		}
		if e != nil {
			res.Losses = e.Losses
		}
	}
	if res.Skipped == "" {
		location, err := r.sink.Write(r.ctx, e)
		switch {
		case err == nil:
			res.Location, res.Losses = location, e.Losses
		case r.ctx.Err() != nil:
			return stop{r.ctx.Err()}
		case errors.Is(err, ErrSkipItem):
			res.Skipped, res.Err, res.Losses = SkipFailed, err, e.Losses
		default:
			return stop{fmt.Errorf("convert: writing item %d: %w", res.Index, err)}
		}
	}
	r.count(res)
	if r.c.store.progress != nil {
		r.c.store.progress(res)
	}
	return nil
}

func (c *config) inDates(s *srcItem) bool {
	if c.store.from.IsZero() && c.store.to.IsZero() {
		return true
	}
	t := s.arrival()
	return !t.IsZero() && (c.store.from.IsZero() || !t.Before(c.store.from)) && (c.store.to.IsZero() || t.Before(c.store.to))
}

func (r *run) count(res StoreResult) {
	rep := &r.report
	rep.Read++
	key := strings.Join(res.Folder, "/")
	f := rep.Folders[key]
	f.Read++
	if res.Skipped == "" {
		rep.Written++
		f.Written++
	} else {
		rep.Skipped++
		rep.SkippedBy[res.Skipped]++
	}
	rep.Folders[key] = f
	if res.Err != nil && (r.c.store.maxErrors < 0 || len(rep.Errors) < cmp.Or(r.c.store.maxErrors, 100)) {
		rep.Errors = append(rep.Errors, ItemError{res.Index, res.Folder, res.Err})
	}
	lossy, other := false, false
	seen := map[[2]string]bool{}
	for _, l := range res.Losses {
		lossy = lossy || l.Kind != item.LossInternal
		k := [2]string{string(l.Family), string(l.Code)}
		if seen[k] {
			continue
		}
		seen[k] = true
		t := r.totals[k]
		if t == nil {
			if r.c.store.maxLossCodes >= 0 && len(r.totals) >= cmp.Or(r.c.store.maxLossCodes, 10_000) {
				other = true
				continue
			}
			t = &LossTotal{Family: l.Family, Code: l.Code, Kind: l.Kind, Example: l.Name}
			r.totals[k] = t
		}
		t.Items++
	}
	if other {
		r.other++
	}
	if lossy && res.Skipped == "" {
		rep.WithContentLoss++
	}
}

func (r *run) finish() StoreReport {
	for _, t := range r.totals {
		r.report.Losses = append(r.report.Losses, *t)
	}
	if r.other > 0 {
		r.report.Losses = append(r.report.Losses, LossTotal{Family: FamilyStore, Code: CodeOtherLosses, Kind: item.LossApproximated, Items: r.other})
	}
	slices.SortFunc(r.report.Losses, func(a, b LossTotal) int {
		return cmp.Or(cmp.Compare(b.Items, a.Items), cmp.Compare(a.Family, b.Family), cmp.Compare(a.Code, b.Code))
	})
	return r.report
}

// To returns one item in the format to: the message for the mail stores,
// without the framing of an mbox record or an .emlx file, and the file for the
// others, [item.FormatOFT] among them. It returns nil content and no error when
// the format cannot hold an item of this kind. The items are those this module
// reads: *eml.Message, *mapi.Message and what wraps one, *olm.Item,
// *contact.Card and *calendar.Component. [item.FormatPST] is not a form of one
// item, and it or a format that is not written gives a *item.FormatError.
//
// An item that can tell that part of its source fails a checksum, as a
// message of a PST can, is read once more to ask it, and the report says
// [CodeChecksumMismatch]. [ToMIME] takes the Outlook properties alone and
// cannot.
func To(it item.Item, to item.Format, opts ...Option) ([]byte, item.LossReport, error) {
	template := to == item.FormatOFT
	if template {
		to = item.FormatMSG
	} else if to == item.FormatPST || !slices.Contains(targets, to) {
		return nil, nil, unwritable(to)
	}
	c := newConfig(opts)
	c.template = template
	s, err := sourceOf(it)
	if err != nil {
		return nil, nil, err
	}
	e, skip, err := c.encode(s, to)
	if err != nil || skip != "" {
		return nil, nil, err
	}
	content, err := readContent(e.Content)
	if err != nil {
		return nil, nil, err
	}
	if v, ok := it.(interface{ ChecksumFailed() (bool, error) }); ok {
		failed, err := v.ChecksumFailed()
		if err != nil {
			return nil, nil, err
		}
		if failed {
			e.Losses = append(e.Losses, item.Loss{Family: item.FamilyMAPI, Name: "message", Kind: item.LossApproximated,
				Code: CodeChecksumMismatch, Reason: "part of the source fails its checksum and is carried as stored"})
		}
	}
	return content, e.Losses, nil
}

func readContent(c item.Content) ([]byte, error) {
	r, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}
