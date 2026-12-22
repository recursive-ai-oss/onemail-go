package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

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

// recovererFor tells the input's kind. PST, OST and DBX recovery are added
// here.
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
		return nil, fmt.Errorf("recovering a %s store is not supported yet", s.format)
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
	for it, err := range a.Items() {
		if err != nil {
			return nil, err
		}
		if it.Kind() == item.KindOther {
			continue
		}
		r := recovered{Source: it.EntryName(), Status: "live"}
		if status, _, _ := it.Recovery(); status == olm.Partial {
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
		if err != nil {
			report.Counts["failed"]++
			continue
		}
		r.File, err = filepath.Rel(output, path)
		if err != nil {
			return nil, err
		}
		report.Counts[r.Status]++
		report.Items = append(report.Items, r)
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
	r, err := pst.Recover(input, opts...)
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
