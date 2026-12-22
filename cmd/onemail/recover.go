package main

import (
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"

	"recursiveai.org/go/onemail/dbx"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/pst"
)

type recoverOptions struct {
	format                       string
	duplicates, forensic, header bool
}

type recovered struct {
	File    string   `json:"file"`
	Source  string   `json:"source,omitempty"`
	Status  string   `json:"status"`
	Defects []string `json:"defects,omitempty"`
}

type recoveryReport struct {
	Input  string         `json:"input"`
	Format string         `json:"format"`
	Items  []recovered    `json:"items"`
	Damage []string       `json:"damage,omitempty"`
	Counts map[string]int `json:"counts"`
}

// A recoverer writes what it can get out of one kind of input below the output
// directory, with a report of it.
type recoverer func(input, output string, o recoverOptions) (*outcome, error)

// outcome is the report a recovery writes and its counts.
type outcome struct {
	report        any
	items, failed int
}

// recovererFor tells the input's kind.
var recovererFor = func(input string, o recoverOptions) (recoverer, error) {
	// A destroyed header leaves nothing to tell the format by.
	if o.header {
		return recoverPST, nil
	}
	s, err := openSource(input)
	if err != nil {
		// A damaged archive may not be told by its content any more.
		if a, e := olm.Open(input, olm.WithRecovery()); e == nil {
			a.Close()
			return recoverOLM, nil
		}
		return nil, fmt.Errorf("%s: %w", input, err)
	}
	s.shut()
	switch s.format {
	case "olm":
		return recoverOLM, nil
	case "pst", "ost":
		return recoverPST, nil
	case "dbx":
		return recoverDBX, nil
	}
	return nil, fmt.Errorf("%s: recovery reads PST, OST, DBX and OLM, not %s", input, s.format)
}

func recoverCommand(args []string, w io.Writer) error {
	var o recoverOptions
	rest, err := flags{"--format": &o.format, "--include-duplicates": &o.duplicates, "--forensic": &o.forensic,
		"--pst": &o.header}.parse(args)
	if err != nil {
		return err
	}
	if len(rest) != 2 {
		return usagef("recover needs an input and an output directory")
	}
	switch o.format {
	case "":
		o.format = "eml"
	case "eml", "msg":
	default:
		return usagef("unknown recovery format %q", o.format)
	}
	input, output := rest[0], rest[1]
	do, err := recovererFor(input, o)
	if err != nil {
		return err
	}
	if err := outputDirectory(input, output); err != nil {
		return err
	}
	result, err := do(input, output, o)
	if err != nil {
		return err
	}
	err = createFile(filepath.Join(output, "recovery-report.json"), func(f io.Writer) error {
		return writeJSON(f, result.report)
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "recovered %d items\n", result.items)
	if result.failed > 0 {
		return errors.Join(err, errItems)
	}
	return err
}

// recoverOLM writes every item of an archive that can be read.
func recoverOLM(input, output string, o recoverOptions) (*outcome, error) {
	if _, err := os.Stat(input); err != nil {
		return nil, err
	}
	a, err := olm.Open(input, olm.WithRecovery())
	if err != nil {
		return nil, err
	}
	defer a.Close()
	report := &recoveryReport{Input: input, Format: "olm", Items: []recovered{}, Counts: map[string]int{}}
	out := newLayout(output)
	for it, err := range a.Messages() {
		if err != nil {
			return nil, err
		}
		if it.Kind() == item.KindOther {
			continue
		}
		r := recovered{Source: it.EntryName(), Status: "live"}
		if rec := it.Provenance().Recovery; rec != nil && rec.Status == item.RecoveredPartial {
			r.Status = "partial"
		}
		for _, d := range it.Defects() {
			r.Defects = append(r.Defects, string(d.Code))
		}
		e := &entry{folder: it.Provenance().Folder, item: it}
		subject, _ := it.Subject()
		path := out.file(e.folder, subject, "."+o.format)
		if o.format == "msg" {
			err = writeMSG(path, e)
		} else {
			var write func(io.Writer) error
			if write, err = mimeOf(e); err == nil {
				err = createFile(path, write)
			}
		}
		if err := report.add(r, output, path, err); err != nil {
			return nil, err
		}
	}
	for _, d := range a.Damage() {
		report.Damage = append(report.Damage, fmt.Sprintf("%v at %d, %d bytes", d.Kind, d.Offset, d.Length))
	}
	return &outcome{report, len(report.Items), report.Counts["failed"]}, nil
}

func writeMSG(path string, e *entry) error {
	m, err := mapiOf(e)
	if err != nil {
		return err
	}
	return createFile(path, func(w io.Writer) error {
		_, err := msg.Write(w, m)
		return err
	})
}

// recoverDBX writes the messages an Outlook Express database, or the store
// directory of them, no longer lists. Listed messages are not among them: a
// plain conversion reads those.
func recoverDBX(input, output string, o recoverOptions) (*outcome, error) {
	var opts []dbx.RecoveryOption
	if o.duplicates {
		opts = append(opts, dbx.WithDuplicates())
	}
	info, err := os.Stat(input)
	if err != nil {
		return nil, err
	}
	var sources []iter.Seq2[*dbx.Recovered, error]
	var damage func() []item.Defect
	if info.IsDir() {
		s, err := dbx.OpenStore(input)
		if err != nil {
			return nil, err
		}
		for _, f := range s.Folders() {
			sources = append(sources, f.Recover(opts...))
		}
		damage = s.Defects
	} else {
		f, err := dbx.Open(input)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		sources, damage = append(sources, f.Recover(opts...)), f.Defects
	}
	report := &recoveryReport{Input: input, Format: "dbx", Items: []recovered{}, Counts: map[string]int{}}
	out := newLayout(output)
	for _, messages := range sources {
		for m, err := range messages {
			if err != nil {
				return nil, err
			}
			r := recovered{Status: string(m.Status)}
			if len(m.Segments) > 0 {
				r.Source = fmt.Sprintf("offset %d", m.Segments[0])
			}
			for _, d := range m.Defects {
				r.Defects = append(r.Defects, string(d.Code))
			}
			// Text that does not parse is still written, as it was read.
			parsed, parseErr := m.Item(mimeOptions()...)
			subject := ""
			if parseErr == nil {
				subject, _ = parsed.Subject()
			}
			path := out.file(m.Folder, subject, "."+o.format)
			if o.format == "msg" {
				if err = parseErr; err == nil {
					err = writeMSG(path, &entry{item: parsed, raw: m.Open})
				}
			} else {
				var write func(io.Writer) error
				if write, err = mimeOf(&entry{raw: m.Open}); err == nil {
					err = createFile(path, write)
				}
			}
			if err := report.add(r, output, path, err); err != nil {
				return nil, err
			}
		}
	}
	for _, d := range damage() {
		report.Damage = append(report.Damage, string(d.Code))
	}
	return &outcome{report, len(report.Items), report.Counts["failed"]}, nil
}

// add counts an item: as failed when writing it gave err.
func (report *recoveryReport) add(r recovered, output, path string, err error) error {
	if err != nil {
		report.Counts["failed"]++
		return nil
	}
	if r.File, err = filepath.Rel(output, path); err != nil {
		return err
	}
	report.Counts[r.Status]++
	report.Items = append(report.Items, r)
	return nil
}

// recoverPST repairs a PST or OST into a new store, recovered.pst, which holds
// what could be read. --forensic looks for deleted items too.
func recoverPST(input, output string, o recoverOptions) (*outcome, error) {
	var opts []pst.RecoveryOption
	if o.forensic {
		opts = append(opts, pst.WithForensic())
	}
	if o.duplicates {
		opts = append(opts, pst.WithSuperseded())
	}
	r, err := pst.OpenRecovery(input, opts...)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	report, err := r.RepairTo(filepath.Join(output, "recovered.pst"))
	if err != nil {
		return nil, err
	}
	return &outcome{report, report.Written, report.Failed}, nil
}
