package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
	"recursiveai.org/go/onemail/mbox"
)

// report counts what a run did with each item, and writes it as it goes so
// that no list of items is held.
type report struct {
	w       io.Writer
	json    bool
	read    int
	done    int
	skipped map[string]int
	folders []folderCount
	index   map[string]int
	err     error // of writing the report

	// What only a store conversion tells.
	lossy             int
	losses            []lossCount
	defects, problems []string
}

type lossCount struct {
	Family  string `json:"family"`
	Code    string `json:"code"`
	Kind    string `json:"kind"`
	Items   int    `json:"items"`
	Example string `json:"example,omitempty"`
}

type folderCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func newReport(w io.Writer, asJSON bool) *report {
	return &report{w: w, json: asJSON, skipped: map[string]int{}, index: map[string]int{}}
}

func (r *report) item(subject, outcome string) {
	r.read++
	if !r.json {
		return
	}
	err := writeJSON(r.w, struct {
		Type    string `json:"type"`
		Subject string `json:"subject"`
		Outcome string `json:"outcome"`
	}{"item", subject, outcome})
	r.err = errors.Join(r.err, err)
}

func (r *report) written(e *entry) error {
	if e.err != nil {
		r.skip("unreadable", "")
		return nil
	}
	subject, _ := e.item.Subject()
	r.done++
	name := strings.Join(e.folder, "/")
	i, ok := r.index[name]
	if !ok {
		i = len(r.folders)
		r.index[name] = i
		r.folders = append(r.folders, folderCount{Name: name})
	}
	r.folders[i].Count++
	r.item(subject, "written")
	return r.err
}

func (r *report) skip(reason, subject string) {
	r.skipped[reason]++
	r.item(subject, reason)
}

// finish writes the totals. It returns errItems when an item could not be
// read or written; what a format cannot hold is not an error.
func (r *report) finish() error {
	total := 0
	for _, n := range r.skipped {
		total += n
	}
	if r.json {
		r.err = errors.Join(r.err, writeJSON(r.w, struct {
			Type      string         `json:"type"`
			Read      int            `json:"read"`
			Written   int            `json:"written"`
			Skipped   int            `json:"skipped"`
			SkippedBy map[string]int `json:"skippedBy"`
			Folders   []folderCount  `json:"folders"`
			Lossy     int            `json:"withContentLoss,omitempty"`
			Losses    []lossCount    `json:"losses,omitempty"`
			Defects   []string       `json:"defects,omitempty"`
			Errors    []string       `json:"errors,omitempty"`
		}{"summary", r.read, r.done, total, r.skipped, append([]folderCount{}, r.folders...),
			r.lossy, r.losses, r.defects, r.problems}))
	} else {
		_, err := fmt.Fprintf(r.w, "read %d, written %d, skipped %d\n", r.read, r.done, total)
		for _, reason := range slices.Sorted(maps.Keys(r.skipped)) {
			fmt.Fprintf(r.w, "  skipped, %s: %d\n", reason, r.skipped[reason])
		}
		for _, f := range r.folders {
			if f.Name != "" {
				fmt.Fprintf(r.w, "  %s: %d\n", clean(f.Name), f.Count)
			}
		}
		for _, l := range r.losses {
			fmt.Fprintf(r.w, "  loss, %s: %d, as %s\n", clean(l.Code), l.Items, clean(l.Example))
		}
		for _, d := range r.defects {
			fmt.Fprintf(r.w, "  defect: %s\n", clean(d))
		}
		for _, p := range r.problems {
			fmt.Fprintf(r.w, "  error: %s\n", clean(p))
		}
		r.err = errors.Join(r.err, err)
	}
	if r.skipped["unreadable"]+r.skipped["failed"] > 0 {
		return errors.Join(r.err, errItems)
	}
	return r.err
}

// layout names the files and directories an export makes below its output, one
// for each folder of the source, however hostile the folder names are.
type layout struct {
	root  string
	names map[string]string // source path, NUL separated, to output path
	taken map[string]bool   // output paths in lower case
	next  map[string]int    // how many numbered forms of a path are taken
	n     int
}

func newLayout(root string) *layout {
	// "_items" is where calendar and contact items go.
	return &layout{root: root, names: map[string]string{}, next: map[string]int{}, taken: map[string]bool{"_items": true}}
}

// maxDepth is how many levels of folders are kept apart; deeper ones share the
// last directory, which keeps paths within what file systems take.
const maxDepth = 24

// directory returns the directory of a folder, relative to the root.
func (l *layout) directory(folder []string) string {
	if len(folder) > maxDepth {
		folder = folder[:maxDepth]
	}
	rel, key := "", ""
	for _, part := range folder {
		key += "\x00" + part
		known, ok := l.names[key]
		if !ok {
			name := safeName(part, 80)
			if name == "" {
				name = "_"
			}
			known = l.unique(filepath.Join(rel, name))
			l.names[key] = known
		}
		rel = known
	}
	return rel
}

func (l *layout) unique(path string) string {
	out := path
	// The number to try next is kept, so that many of one name cost no more
	// than as many names.
	for key := strings.ToLower(path); l.taken[strings.ToLower(out)]; l.next[key]++ {
		out = path + "~" + strconv.Itoa(l.next[key]+2)
	}
	l.taken[strings.ToLower(out)] = true
	return out
}

// file names the next item's file.
func (l *layout) file(folder []string, subject, extension string) string {
	l.n++
	name := fmt.Sprintf("%06d", l.n)
	if s := safeName(subject, 60); s != "" {
		name += "-" + s
	}
	return filepath.Join(l.root, l.directory(folder), name+extension)
}

type exporter struct {
	format  string
	noOther bool
	out     *layout
	report  *report
	store   *maildir.Store
	// mboxes are the files made so far.
	mboxes map[string]bool
	// mailboxes maps a source folder to its Maildir++ folder.
	mailboxes map[string]string
	taken     map[string]bool
	next      map[string]int // for mailbox names, as layout.next
	// document is the calendar or card file written last.
	document *contentline.Document
}

func exportCommand(args []string, w io.Writer) error {
	var format, folder string
	var noOther, asJSON bool
	rest, err := flags{"--format": &format, "--folder": &folder, "--no-other-items": &noOther, "--json": &asJSON}.parse(args)
	if err != nil {
		return err
	}
	if len(rest) != 2 {
		return usagef("export needs an input and an output directory")
	}
	switch format {
	case "":
		format = "eml"
	case "vcard":
		format = "vcf"
	case "eml", "mbox", "maildir", "ics", "vcf":
	default:
		return usagef("unknown export format %q", format)
	}
	input, output := rest[0], rest[1]
	r := newReport(w, asJSON)
	s, err := openTree(input)
	if errors.Is(err, errUnknown) {
		r.skip("unreadable", "")
		return errors.Join(r.finish(), fmt.Errorf("%s: %w", input, err))
	}
	if err != nil {
		return err
	}
	defer s.shut()
	if err := outputDirectory(input, output); err != nil {
		return err
	}
	x := &exporter{format: format, noOther: noOther, out: newLayout(output), report: r,
		mboxes: map[string]bool{}, mailboxes: map[string]string{}, taken: map[string]bool{}, next: map[string]int{}}
	if format == "maildir" {
		if x.store, err = maildir.NewStore(maildir.Dir(output)); err != nil {
			return err
		}
	}
	folder = strings.Trim(folder, "/")
	found := folder == ""
	err = s.walk(func(e *entry) error {
		if folder != "" {
			path := strings.Join(e.folder, "/")
			if path != folder && !strings.HasPrefix(path, folder+"/") {
				return nil
			}
			found = true
		}
		return x.export(e)
	})
	if err != nil {
		return errors.Join(err, r.finish())
	}
	if !found {
		return fmt.Errorf("no items in a folder %q", folder)
	}
	return r.finish()
}

// export writes one item. It returns an error only when the run cannot go on.
func (x *exporter) export(e *entry) error {
	if e.err != nil {
		x.report.skip("unreadable", "")
		return x.report.err
	}
	subject, _ := e.item.Subject()
	kind := e.item.Kind()
	other := e.raw == nil && (kind == item.KindAppointment || kind == item.KindTask || kind == item.KindJournal ||
		kind == item.KindContact || kind == item.KindDistributionList)
	var err error
	switch {
	case x.format == "ics" || x.format == "vcf":
		err = x.other(e, x.format, false, subject)
	case !other:
		err = x.mail(e, subject)
	case x.noOther:
		err = cannotHold("calendar or contact item left out")
	default:
		extension := "ics"
		if kind == item.KindContact || kind == item.KindDistributionList {
			extension = "vcf"
		}
		err = x.other(e, extension, true, subject)
	}
	var cannot cannotHold
	var pathError *fs.PathError
	switch {
	case err == nil:
		return x.report.written(e)
	case errors.As(err, &cannot):
		x.report.skip(string(cannot), subject)
	case errors.As(err, &pathError):
		return err // the output cannot be written
	default:
		x.report.skip("failed", subject)
	}
	return x.report.err
}

// other writes a calendar or contact item as iCalendar or vCard. A file of the
// source that is already in that form is written once, whole.
func (x *exporter) other(e *entry, extension string, aside bool, subject string) error {
	doc := e.document
	if doc != nil {
		if card := e.item.Kind() == item.KindContact || e.item.Kind() == item.KindDistributionList; card != (extension == "vcf") {
			return cannotHold("no " + extension + " form of this item")
		}
		if doc == x.document {
			return nil
		}
		x.document = doc
	} else {
		var err error
		if doc, err = itemDocument(e.item, extension == "vcf"); err != nil {
			return err
		}
	}
	path := x.out.file(e.folder, subject, "."+extension)
	if aside {
		path = filepath.Join(x.out.root, "_items", filepath.Base(path))
	}
	return createFile(path, func(w io.Writer) error { _, err := w.Write(doc.Encode()); return err })
}

func (x *exporter) mail(e *entry, subject string) error {
	write, err := mimeOf(e)
	if err != nil {
		return err
	}
	switch x.format {
	case "eml":
		return createFile(x.out.file(e.folder, subject, ".eml"), write)
	case "maildir":
		return deliver(x.store, x.mailbox(e.folder), e, write)
	}
	var b bytes.Buffer
	if err := write(&b); err != nil {
		return err
	}
	rel := x.out.directory(e.folder)
	if rel == "" {
		rel = "messages"
	}
	path := filepath.Join(x.out.root, rel+".mbox")
	add := func(w io.Writer) error {
		m := mbox.NewWriter(w)
		return errors.Join(m.WriteMessage(&b, "", e.received), m.Close())
	}
	if !x.mboxes[path] {
		x.mboxes[path] = true
		return createFile(path, add)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	return errors.Join(add(f), f.Close())
}

// mailbox names the Maildir++ folder of a source folder: the names joined by
// dots, the inbox for none.
func (x *exporter) mailbox(folder []string) string {
	if len(folder) > maxDepth {
		folder = folder[:maxDepth]
	}
	key := strings.Join(folder, "\x00")
	if name, ok := x.mailboxes[key]; ok {
		return name
	}
	var parts []string
	length := 0
	for _, part := range folder {
		p := safeName(strings.ReplaceAll(part, ".", "_"), 80)
		if p == "" {
			p = "_"
		}
		// The whole name is one file name.
		if length += len(p) + 1; length > 200 {
			break
		}
		parts = append(parts, p)
	}
	name := strings.Join(parts, ".")
	for base := name; name != "" && x.taken[strings.ToLower(name)]; x.next[strings.ToLower(base)]++ {
		name = base + "~" + strconv.Itoa(x.next[strings.ToLower(base)]+2)
	}
	x.taken[strings.ToLower(name)] = true
	x.mailboxes[key] = name
	return name
}
