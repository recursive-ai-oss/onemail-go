package pst

// Repair: what a recovery finds, written into a new store by the builder.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ndb"
)

// ErrRepairSource is returned for an attempt to write a repaired store over the
// file being recovered.
var ErrRepairSource = errors.New("pst: a repaired store cannot be written over the file being recovered")

// RecoveryPropertySet is the property set of the three named properties a
// repaired item carries: OneMailRecoveryStatus, OneMailRecoverySource and
// OneMailRecoveryReason.
var RecoveryPropertySet = mapi.GUID{0x4e, 0x2f, 0x1c, 0x6f, 0x39, 0x0a, 0xd1, 0x4b, 0x9d, 0x5e, 0x6a, 0x1e, 0x3d, 0x9c, 0x5b, 0x01}

// The names of the properties of [RecoveryPropertySet].
const (
	recoveryStatusName = "OneMailRecoveryStatus"
	recoverySourceName = "OneMailRecoverySource"
	recoveryReasonName = "OneMailRecoveryReason"
)

// The standard folders of a store (MS-PST section 2.4.3).
const (
	pidIpmSubTreeEntryID    mapi.ID = 0x35e0
	entryIDLength                   = 24
	recoveredFolderName             = "Recovered"
	recoveredFolderClass            = "IPF.Note"
	unnamedFolderNamePrefix         = "Folder "
)

// RepairedItem is one item of a [RepairReport].
type RepairedItem struct {
	NID    ndb.NID             `json:"nid,omitempty"`
	BID    ndb.BID             `json:"bid,omitempty"`
	Status item.RecoveryStatus `json:"status"`
	Reason string              `json:"reason"`
	// Folder is the folder the item was in and Target the folder of the new
	// store it was written to, each as names from the root.
	Folder []string     `json:"folder,omitempty"`
	Target []string     `json:"target"`
	Ranges []item.Range `json:"ranges,omitempty"`
	Lost   []item.Range `json:"lost,omitempty"`
	Defect []item.Code  `json:"defects,omitempty"`
	// DroppedProperties lists the values left out because they could not be
	// read in full, or were beyond the bytes a repair copies (see
	// [WithMaxRepairBytes]). At most 1,000 of the latter are named.
	DroppedProperties []string `json:"droppedProperties,omitempty"`
	// Error says why the item could not be written, "" when it was.
	Error string `json:"error,omitempty"`
}

// RepairReport says what a repair wrote.
type RepairReport struct {
	Written  int                         `json:"written"`
	Failed   int                         `json:"failed"`
	ByStatus map[item.RecoveryStatus]int `json:"byStatus"`
	// ANSISource reports that the source was an ANSI store; the new store is
	// always a Unicode one.
	ANSISource   bool           `json:"ansiSource"`
	HeaderUsable bool           `json:"headerUsable"`
	Stats        RecoveryStats  `json:"stats"`
	Items        []RepairedItem `json:"items"`
	// Unreadable lists the message nodes nothing could be read from.
	Unreadable []Unreadable  `json:"unreadable,omitempty"`
	Defects    []item.Defect `json:"defects,omitempty"`
	FileLength int64         `json:"fileLength"`
	// The blocks, nodes and allocation maps of the new store, and the bytes its
	// maps record as free.
	Blocks         int   `json:"blocks"`
	Nodes          int   `json:"nodes"`
	AllocationMaps int   `json:"allocationMaps"`
	FreeBytes      int64 `json:"freeBytes"`
}

// RepairTo writes what recovery finds into a new store at name, which must not
// exist. Folders keep their names and container classes; their other
// properties are not kept. Items that are not [Recovered.PlaceInFolder] go
// under "Recovered", then their status, then the folder they were in. A value
// that could not be read in full is left out and listed in the report. Each
// item carries the named properties of [RecoveryPropertySet].
//
// Creating a store fails when name exists. Where the recovery does not read a
// file (see [Recovery.Repair]), it cannot say that name is its source.
func (r *Recovery) RepairTo(name string, opts ...WriteOption) (*RepairReport, error) {
	return r.RepairToContext(context.Background(), name, opts...)
}

// RepairToContext is [Recovery.RepairTo] that stops when the context ends,
// leaving a file that is not a store.
func (r *Recovery) RepairToContext(ctx context.Context, name string, opts ...WriteOption) (*RepairReport, error) {
	if source, ok := r.sourceInfo(); ok {
		if info, err := os.Stat(name); err == nil && os.SameFile(source, info) {
			return nil, ErrRepairSource
		}
	}
	b, err := Create(name, opts...)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	return r.repair(ctx, b)
}

// Repair is [Recovery.RepairTo] on out, which it cuts to nothing. It returns
// [ErrRepairSource] when out is the source, which it can tell when both are the
// same value or the recovery reads a file and out is one. A source read through
// another kind of reader, such as a section of a file, is not recognised: the
// caller must see that out is something else.
func (r *Recovery) Repair(out ndb.Output, opts ...WriteOption) (*RepairReport, error) {
	return r.RepairContext(context.Background(), out, opts...)
}

// RepairContext is [Recovery.Repair] that stops when the context ends.
func (r *Recovery) RepairContext(ctx context.Context, out ndb.Output, opts ...WriteOption) (*RepairReport, error) {
	if r.isSource(out) {
		return nil, ErrRepairSource
	}
	b, err := NewBuilder(out, opts...)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	return r.repair(ctx, b)
}

func (r *Recovery) isSource(out ndb.Output) bool {
	source, ok := r.sourceInfo()
	if f, isFile := out.(interface{ Stat() (os.FileInfo, error) }); ok && isFile {
		info, err := f.Stat()
		return err == nil && os.SameFile(source, info)
	}
	// Comparing two values of one uncomparable type would panic.
	if t := reflect.TypeOf(out); t == nil || !t.Comparable() {
		return false
	}
	return any(out) == any(r.src)
}

// folderMap places the folders of the source in the new store.
type folderMap struct {
	r *Recovery
	// copies is the bytes of values still to be copied, and spare those left
	// for what each item keeps once copies are used up.
	copies, spare int64
	b             *Builder
	ipm           ndb.NID
	made          map[*Folder]*FolderWriter
	used          map[*FolderWriter]bool
	// limited is set once a value has been left out for its size.
	limited bool
}

func (m *folderMap) child(parent *FolderWriter, name, class string) (*FolderWriter, error) {
	if c := parent.Folder(name); c != nil && !m.used[c] {
		return c, nil
	}
	return parent.CreateFolder(name, class)
}

func (m *folderMap) folder(f *Folder) (*FolderWriter, error) {
	// Up to the first folder already placed, then down.
	var chain []*Folder
	var out *FolderWriter
	for at := f; ; at = at.parent {
		if w := m.made[at]; w != nil {
			out = w
			break
		}
		if at.ID == m.ipm {
			out = m.b.IPMSubtree()
			m.made[at] = out
			break
		}
		if at.parent == nil {
			out = m.b.Root()
			m.made[at] = out
			break
		}
		chain = append(chain, at)
	}
	for _, at := range slices.Backward(chain) {
		name := at.Name
		if name == "" {
			name = fmt.Sprintf("%s0x%x", unnamedFolderNamePrefix, uint32(at.ID))
		}
		// A search folder of the source is not written; its like holds nothing.
		if !out.IsSearch() {
			w, err := m.child(out, name, at.ContainerClass())
			if err != nil {
				return nil, err
			}
			out = w
		}
		m.made[at], m.used[out] = out, true
	}
	return out, nil
}

// names is the path of a folder being built.
func names(f *FolderWriter) []string {
	var out []string
	for ; f.Parent() != nil; f = f.Parent() {
		out = append(out, f.Name())
	}
	slices.Reverse(out)
	return out
}

var statusFolders = map[item.RecoveryStatus]string{
	item.RecoveredLive: "Live", item.RecoveredSoftDeleted: "SoftDeleted", item.RecoveredOrphaned: "Orphaned",
	item.RecoveredFreeSpace: "FreeSpace", item.RecoveredPartial: "Partial",
}

// target is the folder an item is written to.
func (m *folderMap) target(it *Recovered) (*FolderWriter, error) {
	folder := it.Message.Folder
	if it.PlaceInFolder && folder != nil && !folder.Search {
		return m.folder(folder)
	}
	out, err := m.b.IPMSubtree().GetOrCreateFolder(recoveredFolderName, recoveredFolderClass)
	if err != nil {
		return nil, err
	}
	if out, err = out.GetOrCreateFolder(statusFolders[it.Status], recoveredFolderClass); err != nil {
		return nil, err
	}
	if folder == nil {
		return out, nil
	}
	var chain []*Folder
	for at := folder; at.parent != nil && at.ID != m.ipm; at = at.parent {
		chain = append(chain, at)
	}
	for _, at := range slices.Backward(chain) {
		if at.Name == "" {
			continue
		}
		if out, err = out.GetOrCreateFolder(at.Name, at.ContainerClass()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Recovery) repair(ctx context.Context, b *Builder) (*RepairReport, error) {
	m := &folderMap{r: r, b: b, ipm: nidIPMSubtree, made: map[*Folder]*FolderWriter{}, used: map[*FolderWriter]bool{},
		copies: scaled(r.cfg.repairBytes, 64<<20, 16, r.size), spare: scaled(0, 64<<20, 16, r.size)}
	if id, ok := r.store.Properties().Binary(pidIpmSubTreeEntryID); ok && len(id) == entryIDLength {
		m.ipm = ndb.NID(binary.LittleEndian.Uint32(id[entryIDLength-4:]))
	}
	for _, f := range r.store.folders {
		if !f.Search {
			if _, err := m.folder(f); err != nil {
				return nil, err
			}
		}
	}
	report := &RepairReport{ByStatus: map[item.RecoveryStatus]int{}, ANSISource: r.header.Layout == ndb.ANSI,
		HeaderUsable: r.headerUsable, Items: []RepairedItem{}}
	for it, err := range r.Items() {
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, err := r.repairItem(m, it)
		if err != nil {
			return nil, err
		}
		if entry.Error == "" {
			report.Written++
			report.ByStatus[it.Status]++
		} else {
			report.Failed++
		}
		report.Items = append(report.Items, entry)
	}
	summary, err := b.Complete()
	if err != nil {
		return nil, err
	}
	report.Stats, report.Unreadable, report.Defects = r.Stats(), r.Unreadable(), r.Defects()
	report.FileLength = summary.FileSize
	report.Blocks, report.Nodes = summary.Blocks, summary.Nodes
	report.AllocationMaps, report.FreeBytes = summary.AllocationMaps, summary.FreeBytes
	return report, nil
}

func (r *Recovery) repairItem(m *folderMap, it *Recovered) (RepairedItem, error) {
	entry := RepairedItem{NID: it.NID, BID: it.BID, Status: it.Status, Reason: it.Reason,
		Ranges: it.Ranges, Lost: it.Lost}
	if f := it.Message.Folder; f != nil {
		entry.Folder = f.Path()
	}
	for _, d := range it.Defects {
		entry.Defect = append(entry.Defect, d.Code)
	}
	for _, v := range it.Missing {
		s := fmt.Sprintf("0x%04x", uint16(v.ID))
		if v.Subnode != 0 {
			s += fmt.Sprintf(" in subnode 0x%x", uint32(v.Subnode))
		}
		entry.DroppedProperties = append(entry.DroppedProperties, s)
	}
	msg := it.Message.Message
	if err := dropIncomplete(msg); err != nil {
		return entry, err
	}
	if err := m.fit(msg, &entry); err != nil {
		return entry, err
	}
	var source strings.Builder
	fmt.Fprintf(&source, "nid=0x%x;bid=0x%x;ranges=%s;lost=%s", uint32(it.NID), uint64(it.BID),
		rangeText(it.Ranges), rangeText(it.Lost))
	for _, p := range []struct{ name, value string }{
		{recoveryStatusName, string(it.Status)},
		{recoverySourceName, source.String()},
		{recoveryReasonName, it.Reason},
	} {
		name := mapi.PropertyName{Set: RecoveryPropertySet, Name: p.name}
		// A store repaired before has them already.
		msg.Props = mapi.NewBag(slices.DeleteFunc(slices.Collect(msg.Props.All()), func(q mapi.Property) bool {
			return q.Name != nil && *q.Name == name
		})...)
		msg.Props.Add(mapi.String(name, p.value))
	}
	folder, err := m.target(it)
	if err != nil {
		return entry, err
	}
	entry.Target = names(folder)
	if it.Message.Associated {
		_, err = folder.AddAssociatedMessage(msg)
	} else {
		_, err = folder.AddMessage(msg)
	}
	if err != nil {
		// A builder that can go no further says so for every later item.
		if m.b.usable() != nil {
			return entry, err
		}
		entry.Error = err.Error()
	}
	return entry, nil
}

const (
	// itemAllowance is what each item keeps once a repair has copied its bytes.
	itemAllowance = 64 << 10
	// maxDropped is how many left-out values the report names for one item.
	maxDropped = 1000
)

// fit counts the bytes of the values of a message and all it holds against what
// the repair may copy, and removes those that do not fit.
func (m *folderMap) fit(msg *mapi.Message, entry *RepairedItem) error {
	allowance := int64(itemAllowance)
	dropped := 0
	fits := func(o *mapi.Object, place string) error {
		var kept []mapi.Property
		cut := false
		for p := range o.Props.All() {
			var size int64
			for i := range p.Count() {
				n, err := p.ValueSize(i)
				if err != nil {
					return err
				}
				size += n
			}
			switch {
			case size <= m.copies:
				m.copies -= size
			case size <= min(allowance, m.spare):
				allowance, m.spare = allowance-size, m.spare-size
			default:
				cut = true
				if dropped++; dropped <= maxDropped {
					entry.DroppedProperties = append(entry.DroppedProperties, fmt.Sprintf("0x%04x%s", uint16(p.ID()), place))
				}
				continue
			}
			kept = append(kept, p)
		}
		if cut {
			o.Props = mapi.NewBag(kept...)
			if !m.limited {
				m.limited = true
				m.r.report(DefectLimitReached, -1)
			}
		}
		return nil
	}
	queue := []*mapi.Message{msg}
	for len(queue) > 0 {
		msg, queue = queue[len(queue)-1], queue[:len(queue)-1]
		if err := fits(&msg.Object, ""); err != nil {
			return err
		}
		recipients, err := msg.RecipientTable()
		if err != nil {
			return err
		}
		for i, to := range recipients {
			if err := fits(&to.Object, fmt.Sprintf(" of recipient %d", i)); err != nil {
				return err
			}
		}
		attachments, err := msg.AttachmentTable()
		if err != nil {
			return err
		}
		for i, a := range attachments {
			if err := fits(&a.Object, fmt.Sprintf(" of attachment %d", i)); err != nil {
				return err
			}
			inner, err := a.Message()
			if err != nil {
				return err
			}
			if inner != nil {
				queue = append(queue, inner)
			}
		}
	}
	if dropped > maxDropped {
		entry.DroppedProperties = append(entry.DroppedProperties, fmt.Sprintf("and %d more", dropped-maxDropped))
	}
	return nil
}

func rangeText(list []item.Range) string {
	var s []string
	for _, v := range list {
		s = append(s, fmt.Sprintf("%d+%d", v.Offset, v.Length))
	}
	return strings.Join(s, ",")
}

// dropIncomplete removes the values that have holes from a message and all it
// holds.
func dropIncomplete(m *mapi.Message) error {
	drop := func(o *mapi.Object) {
		for p := range o.Props.All() {
			if Incomplete(p) {
				o.Props = mapi.NewBag(slices.DeleteFunc(slices.Collect(o.Props.All()), Incomplete)...)
				return
			}
		}
	}
	queue := []*mapi.Message{m}
	for len(queue) > 0 {
		m, queue = queue[len(queue)-1], queue[:len(queue)-1]
		drop(&m.Object)
		recipients, err := m.RecipientTable()
		if err != nil {
			return err
		}
		for _, to := range recipients {
			drop(&to.Object)
		}
		attachments, err := m.AttachmentTable()
		if err != nil {
			return err
		}
		for _, a := range attachments {
			drop(&a.Object)
			inner, err := a.Message()
			if err != nil {
				return err
			}
			if inner != nil {
				queue = append(queue, inner)
			}
		}
	}
	return nil
}
