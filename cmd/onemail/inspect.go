package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
)

// clean makes text that may come from a message safe for a terminal: control
// characters, which include the escape that starts terminal sequences, and
// direction overrides become spaces.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
}

// writeJSON writes v as one line, with no raw control character in it.
func writeJSON(w io.Writer, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	line := b.Bytes()
	// encoding/json escapes the C0 controls but writes DEL and C1 as they are.
	var out []byte
	for i := 0; i < len(line); {
		r, n := utf8.DecodeRune(line[i:])
		if r >= 0x7f && r <= 0x9f {
			out = fmt.Appendf(out, `\u%04x`, r)
		} else {
			out = append(out, line[i:i+n]...)
		}
		i += n
	}
	_, err := w.Write(out)
	return err
}

type jsonAttachment struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
	Size *int64 `json:"size,omitempty"`
}

type jsonContainer struct {
	Type   string `json:"type"`
	Path   string `json:"path"`
	Format string `json:"format"`
	Error  string `json:"error,omitempty"`
}

type jsonItem struct {
	Type        string           `json:"type"`
	Folder      []string         `json:"folder,omitempty"`
	Kind        string           `json:"kind"`
	Subject     string           `json:"subject"`
	From        []string         `json:"from"`
	To          []string         `json:"to,omitempty"`
	Date        string           `json:"date,omitempty"`
	Attachments []jsonAttachment `json:"attachments"`
	Defects     []string         `json:"defects"`
}

type inspector struct {
	w                    io.Writer
	json, sizes, defects bool
	read                 int
}

func inspectCommand(args []string, w io.Writer) error {
	in := &inspector{w: w}
	paths, err := flags{"--json": &in.json, "--sizes": &in.sizes, "--defects": &in.defects}.parse(args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return usagef("inspect needs a file or directory")
	}
	failed := false
	for _, path := range paths {
		s, err := openSource(path)
		if errors.Is(err, errUnknown) {
			if info, e := os.Stat(path); e == nil && info.IsDir() {
				err = walkTree(path, func(file string, _ []string, s *source, err error) error {
					ok, werr := in.one(file, s, err)
					failed = failed || !ok
					return werr
				})
				if err != nil {
					return err
				}
				continue
			}
		}
		ok, werr := in.one(path, s, err)
		if werr != nil {
			return werr
		}
		failed = failed || !ok
	}
	// One unreadable file among others is reported, not fatal.
	if failed && in.read == 0 {
		return errors.New("nothing could be read")
	}
	return nil
}

// one lists a source. ok is false when it could not be read; the error is one
// of writing the output.
func (in *inspector) one(path string, s *source, openErr error) (ok bool, err error) {
	problem := func(format string, e error) (bool, error) {
		message := e.Error()
		var pe *fs.PathError
		if errors.As(e, &pe) {
			message = pe.Err.Error()
		}
		if in.json {
			return false, writeJSON(in.w, jsonContainer{"container", path, format, message})
		}
		_, err := fmt.Fprintf(in.w, "%s: %s\n", clean(path), clean(message))
		return false, err
	}
	if openErr != nil {
		return problem("unknown", openErr)
	}
	defer s.shut()
	if in.json {
		err = writeJSON(in.w, jsonContainer{Type: "container", Path: path, Format: s.format})
	} else {
		_, err = fmt.Fprintf(in.w, "%s: %s\n", clean(path), s.format)
	}
	if err != nil {
		return false, err
	}
	var writeErr error
	walkErr := s.walk(func(e *entry) error {
		if e.err != nil {
			_, writeErr = problem(s.format, e.err)
			return writeErr
		}
		in.read++
		writeErr = in.item(e)
		return writeErr
	})
	if writeErr != nil {
		return false, writeErr
	}
	if walkErr != nil {
		return problem(s.format, walkErr)
	}
	return true, nil
}

func (in *inspector) item(e *entry) error {
	it := e.item
	out := jsonItem{Type: "item", Folder: e.folder, Kind: it.Kind().String(), From: []string{},
		Attachments: []jsonAttachment{}, Defects: []string{}}
	out.Subject, _ = it.Subject()
	for _, a := range it.From() {
		out.From = append(out.From, address(a))
	}
	for _, a := range it.To() {
		out.To = append(out.To, address(a))
	}
	if d, ok := it.Sent(); ok {
		layout := "2006-01-02T15:04:05"
		if d.ZoneKnown {
			layout += "Z07:00"
		}
		out.Date = d.Time.Format(layout)
	}
	attachments, err := it.Attachments()
	if err != nil {
		out.Defects = append(out.Defects, "attachments-unreadable")
	}
	for _, a := range attachments {
		j := jsonAttachment{Name: a.FileName, Type: a.ContentType}
		if in.sizes && a.Content != nil && !a.Missing {
			if n, err := a.Content.Size(); err == nil {
				j.Size = &n
			}
		}
		out.Attachments = append(out.Attachments, j)
	}
	for _, d := range it.Defects() {
		out.Defects = append(out.Defects, string(d.Code))
	}
	if in.json {
		return writeJSON(in.w, out)
	}

	var b strings.Builder
	b.WriteString("  ")
	if len(e.folder) > 0 {
		b.WriteString("[" + strings.Join(e.folder, "/") + "] ")
	}
	if out.Date != "" {
		b.WriteString(out.Date + "  ")
	}
	if len(out.From) > 0 {
		b.WriteString(out.From[0] + "  ")
	}
	b.WriteString(out.Subject)
	if it.Kind() != item.KindMessage {
		b.WriteString("  (" + out.Kind + ")")
	}
	for _, a := range out.Attachments {
		b.WriteString("  +" + a.Name)
		if a.Size != nil {
			fmt.Fprintf(&b, " (%d bytes)", *a.Size)
		}
	}
	if len(out.Defects) > 0 {
		fmt.Fprintf(&b, "  defects: %d", len(out.Defects))
	}
	if _, err := fmt.Fprintln(in.w, clean(b.String())); err != nil {
		return err
	}
	if in.defects {
		for _, d := range out.Defects {
			if _, err := fmt.Fprintf(in.w, "    defect: %s\n", clean(d)); err != nil {
				return err
			}
		}
	}
	return nil
}

func address(a item.Address) string {
	if a.Addr != "" {
		return a.Addr
	}
	if a.X500 != "" {
		return a.X500
	}
	return a.Name
}
