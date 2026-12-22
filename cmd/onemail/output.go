package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Nothing here replaces a file: files are created with O_EXCL, which also
// refuses a link already at the name, and directories must be empty.

// createFile makes a new file, its directory included, and has write fill it.
// A file that could not be written whole is removed again.
func createFile(path string, write func(io.Writer) error) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s exists and is not replaced", path)
		}
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			os.Remove(path)
		}
	}()
	return write(f)
}

// outputDirectory makes the directory a command writes into. It must be new or
// empty, and must not lie inside the input.
func outputDirectory(input, output string) error {
	if info, err := os.Stat(input); err == nil && info.IsDir() {
		in, out := resolve(input), resolve(output)
		if rel, err := filepath.Rel(in, out); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("the output %s lies inside the input", output)
		}
	}
	entries, err := os.ReadDir(output)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return os.MkdirAll(output, 0o777)
	case err != nil:
		return err
	case len(entries) > 0:
		return fmt.Errorf("the output directory %s is not empty", output)
	}
	return nil
}

// resolve follows the links of the part of a path that exists.
func resolve(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	rest := ""
	for {
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return filepath.Join(abs, rest)
		}
		rest = filepath.Join(filepath.Base(abs), rest)
		abs = parent
	}
}

// safeName makes one path element of a name from a message or a store: no
// separators, no names that mean something to a file system, at most most
// bytes. It returns "" for a name with nothing left.
func safeName(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.In(r, unicode.Cf) || strings.ContainsRune(`/\<>:"|?*`, r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(s, "_"))
	if len(s) > most {
		n := most
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	// Windows drops trailing dots and spaces, and "." and ".." are not names.
	s = strings.TrimRight(strings.TrimLeft(s, " "), " .")
	if s == "" {
		return ""
	}
	if reserved(s) {
		s = "_" + s
	}
	return s
}

// reserved reports a Windows device name, with or without an extension.
func reserved(s string) bool {
	stem, _, _ := strings.Cut(s, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if rest, ok := strings.CutPrefix(stem, "COM"); ok {
		return len([]rune(rest)) == 1 && strings.ContainsAny(rest, "0123456789¹²³")
	}
	if rest, ok := strings.CutPrefix(stem, "LPT"); ok {
		return len([]rune(rest)) == 1 && strings.ContainsAny(rest, "0123456789¹²³")
	}
	return false
}
