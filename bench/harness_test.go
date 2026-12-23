package bench_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// A contender is one library's way of doing the work of a row.
type contender struct {
	name string
	// check does the work once and verifies everything it produced.
	check func() error
	// run is the timed operation.
	run func() error
}

// A row is one comparison: every contender does the same work on the same input.
type row struct {
	name string
	// bytes is the size of the input, for throughput; 0 when that means nothing.
	bytes      int64
	contenders []contender
}

// rowSets are registered by each file's init; building a row is deferred so
// that a filtered run generates only the inputs it uses.
var rowSets []struct {
	name  string
	build func() ([]row, error)
}

func register(name string, build func() ([]row, error)) {
	rowSets = append(rowSets, struct {
		name  string
		build func() ([]row, error)
	}{name, sync.OnceValues(build)})
}

// ours is the name of this library's contender in every row. Further
// contenders of ours, with another option, have it as a prefix.
const ours = "onemail"

func safe(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return f()
}

// TestCorrect runs every contender's check. A wrong answer from this library
// fails the test; a wrong answer from another is logged and its row is not
// timed.
func TestCorrect(t *testing.T) {
	for _, set := range rowSets {
		t.Run(set.name, func(t *testing.T) {
			rows, err := set.build()
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range rows {
				for _, c := range r.contenders {
					err := safe(c.check)
					switch {
					case err == nil:
						t.Logf("CHECK %s/%s ok", r.name, c.name)
					case strings.HasPrefix(c.name, ours):
						t.Errorf("CHECK %s/%s: %v", r.name, c.name, err)
					default:
						t.Logf("CHECK %s/%s WRONG: %.300v", r.name, c.name, err)
					}
				}
			}
		})
	}
}

func BenchmarkRows(b *testing.B) {
	for _, set := range rowSets {
		b.Run(set.name, func(b *testing.B) {
			rows, err := set.build()
			if err != nil {
				b.Fatal(err)
			}
			for _, r := range rows {
				b.Run(r.name, func(b *testing.B) {
					for _, c := range r.contenders {
						b.Run(c.name, func(b *testing.B) {
							if err := safe(c.check); err != nil {
								b.Skipf("incorrect: %.300v", err)
							}
							b.ReportAllocs()
							if r.bytes > 0 {
								b.SetBytes(r.bytes)
							}
							for b.Loop() {
								if err := c.run(); err != nil {
									b.Fatal(err)
								}
							}
						})
					}
				})
			}
		})
	}
}

// same reports the first difference between two values of one struct type.
func same(got, want any) error {
	if reflect.DeepEqual(got, want) {
		return nil
	}
	g, w := reflect.ValueOf(got), reflect.ValueOf(want)
	if g.Kind() == reflect.Struct && g.Type() == w.Type() {
		for i := range g.NumField() {
			if a, b := g.Field(i).Interface(), w.Field(i).Interface(); !reflect.DeepEqual(a, b) {
				return fmt.Errorf("%s: got %s, want %s", g.Type().Field(i).Name, short(a), short(b))
			}
		}
	}
	if g.Kind() == reflect.Slice && g.Type() == w.Type() {
		if g.Len() != w.Len() {
			return fmt.Errorf("got %d entries, want %d", g.Len(), w.Len())
		}
		for i := range g.Len() {
			if err := same(g.Index(i).Interface(), w.Index(i).Interface()); err != nil {
				return fmt.Errorf("entry %d: %w", i, err)
			}
		}
	}
	return fmt.Errorf("got %s, want %s", short(got), short(want))
}

func short(v any) string {
	if b, ok := v.([]byte); ok {
		sum := sha256.Sum256(b)
		return fmt.Sprintf("%d bytes %x", len(b), sum[:6])
	}
	s := fmt.Sprintf("%q", fmt.Sprint(v))
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

// lf turns CRLF into LF and drops trailing line breaks: libraries differ in
// what they hand back, and none of it is content.
func lf(b []byte) []byte {
	return bytes.TrimRight(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), "\r\n")
}

func lfs(s string) string { return string(lf([]byte(s))) }

// tempDir holds input files for readers that only take a path. TestMain
// removes it.
var tempDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "onemail-bench-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	tempDir = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
