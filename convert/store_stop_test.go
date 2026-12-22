package convert_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/item"
)

// added is the number of items in the source of the stop tests.
const added = 4

// TestStoreStoppedAdditionKeepsOriginal ends an addition to a PST after each
// item and between the commit and the replacement, both by cancelling and by
// ending the process without any cleanup: the file must be as it was.
func TestStoreStoppedAdditionKeepsOriginal(t *testing.T) {
	if at := os.Getenv("ONEMAIL_STOP_AT"); at != "" {
		// The child process.
		stop, _ := strconv.Atoi(at)
		convert.SetBeforeReplace(func() {
			if stop > added {
				os.Exit(3)
			}
		})
		_, err := convert.Store(context.Background(), os.Getenv("ONEMAIL_STOP_SRC"), os.Getenv("ONEMAIL_STOP_DST"),
			item.FormatPST, convert.WithAddToExisting(), convert.WithProgress(func(r convert.StoreResult) {
				if r.Index+1 == stop {
					os.Exit(3)
				}
			}))
		t.Fatal("not stopped:", err)
	}
	files := map[string]string{}
	for i := range added {
		files[fmt.Sprintf("new/%d.eml", i)] = stored(fmt.Sprintf("new %d", i))
	}
	more := tree(t, files)
	base := filepath.Join(t.TempDir(), "base.pst")
	if _, err := convert.Store(context.Background(), mailbox(t), base, item.FormatPST); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := func(t *testing.T, dst string) {
		t.Helper()
		if now, err := os.ReadFile(dst); err != nil || string(now) != string(original) {
			t.Errorf("the original changed: %v", err)
		}
	}
	fresh := func(t *testing.T) string {
		dst := filepath.Join(t.TempDir(), "store.pst")
		if err := os.WriteFile(dst, original, 0o600); err != nil {
			t.Fatal(err)
		}
		return dst
	}
	for at := 1; at <= added+1; at++ {
		t.Run(fmt.Sprint("killed ", at), func(t *testing.T) {
			dst := fresh(t)
			cmd := exec.Command(os.Args[0], "-test.run=^TestStoreStoppedAdditionKeepsOriginal$")
			cmd.Env = append(os.Environ(), fmt.Sprint("ONEMAIL_STOP_AT=", at), "ONEMAIL_STOP_SRC="+more, "ONEMAIL_STOP_DST="+dst)
			var exit *exec.ExitError
			if out, err := cmd.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 3 {
				if runtime.GOOS == "js" {
					t.Skip("no processes")
				}
				t.Fatalf("%v: %s", err, out)
			}
			unchanged(t, dst)
		})
	}
	for at := 1; at <= added; at++ {
		t.Run(fmt.Sprint("cancelled ", at), func(t *testing.T) {
			dst := fresh(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			report, err := convert.Store(ctx, more, dst, item.FormatPST, convert.WithAddToExisting(),
				convert.WithProgress(func(r convert.StoreResult) {
					if r.Index+1 == at {
						cancel()
					}
				}))
			if !errors.Is(err, context.Canceled) || report.Complete {
				t.Fatalf("%v, complete %t", err, report.Complete)
			}
			unchanged(t, dst)
			if left, _ := os.ReadDir(filepath.Dir(dst)); len(left) != 1 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

// bigMbox writes a mailbox of n messages of about 16 KiB.
func bigMbox(t *testing.T, n int) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "big.mbox")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(f)
	line := strings.Repeat("abcdefgh ", 8) + "\n"
	body := strings.Repeat(line, 16<<10/len(line))
	for i := range n {
		fmt.Fprintf(w, "From a@example.org Mon Jan  1 00:00:00 2024\nSubject: %d\nFrom: a@example.org\n\n%s\n", i, body)
	}
	if err := errors.Join(w.Flush(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return name
}

// peak converts and gives the largest live heap seen, above what was live
// before.
func peak(t *testing.T, source, destination string, to item.Format, items int) int64 {
	t.Helper()
	live := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := live()
	var most int64
	report, err := convert.Store(context.Background(), source, destination, to,
		convert.WithProgress(func(r convert.StoreResult) {
			if (r.Index+1)%(items/8) == 0 {
				most = max(most, live()-before)
			}
		}))
	if err != nil || report.Written != items {
		t.Fatalf("%s: %v, %d written", to, err, report.Written)
	}
	return most
}

// TestStoreMemoryDoesNotGrow converts stores eight times apart in size. The
// larger holds 7 MiB more of messages, so keeping them would show.
func TestStoreMemoryDoesNotGrow(t *testing.T) {
	const small, large = 64, 512
	const allowed = 3 << 20
	sources := map[int]string{small: bigMbox(t, small), large: bigMbox(t, large)}
	stores := map[int]string{}
	for _, to := range []item.Format{item.FormatPST, item.FormatMbox, item.FormatEML} {
		got := map[int]int64{}
		for _, n := range []int{small, large} {
			dst := filepath.Join(t.TempDir(), "out")
			switch to {
			case item.FormatPST:
				dst += ".pst"
				stores[n] = dst
			case item.FormatMbox:
				dst += ".mbox"
			}
			got[n] = peak(t, sources[n], dst, to, n)
		}
		t.Logf("mbox to %s: %d and %d KiB", to, got[small]>>10, got[large]>>10)
		if got[large]-got[small] > allowed {
			t.Errorf("mbox to %s: heap %d bytes for %d messages, %d for %d", to, got[small], small, got[large], large)
		}
	}
	got := map[int]int64{}
	for _, n := range []int{small, large} {
		got[n] = peak(t, stores[n], filepath.Join(t.TempDir(), "out.mbox"), item.FormatMbox, n)
	}
	t.Logf("pst to mbox: %d and %d KiB", got[small]>>10, got[large]>>10)
	if got[large]-got[small] > allowed {
		t.Errorf("pst to mbox: heap %d bytes for %d messages, %d for %d", got[small], small, got[large], large)
	}
}
