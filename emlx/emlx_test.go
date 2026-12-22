package emlx_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"recursiveai.org/go/onemail/emlx"
	"recursiveai.org/go/onemail/item"
)

func written(t testing.TB, message string, info emlx.Info) []byte {
	var out bytes.Buffer
	if err := emlx.Write(&out, []byte(message), info); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestRoundTrip(t *testing.T) {
	date := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	message := "Subject: a\r\n\r\n\x00\xff"
	data := written(t, message, emlx.Info{Flags: item.FlagSeen | item.FlagDraft, DateReceived: date})
	m, err := emlx.NewMessage(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := m.Raw()
	if err != nil || string(raw) != message || m.Flags != item.FlagSeen|item.FlagDraft ||
		!m.Metadata.DateReceived.Equal(date) || !m.Metadata.DateSent.IsZero() {
		t.Errorf("%q %v %+v", raw, err, m.Metadata)
	}
	var again bytes.Buffer
	if _, err := m.WriteTo(&again); err != nil || !bytes.Equal(again.Bytes(), data) {
		t.Errorf("%q %v", again.Bytes(), err)
	}
	it, err := m.Item()
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := it.Date(item.DateDelivery); !ok || !d.Time.Equal(date) || it.Provenance().Format != item.FormatEMLX {
		t.Error(d, it.Provenance())
	}
}

func TestPlistLimits(t *testing.T) {
	nest := func(n int) string {
		return "<plist>" + strings.Repeat("<array>", n) + strings.Repeat("</array>", n) + "</plist>"
	}
	if _, err := emlx.ParsePlist([]byte(nest(32))); err != nil {
		t.Error(err)
	}
	for _, in := range []string{
		nest(33), nest(100_000),
		"<plist><array>" + strings.Repeat("<true/>", 100_000) + "</array></plist>",
		"<plist><string>" + strings.Repeat("x", 1<<20) + "</string></plist>",
	} {
		if _, err := emlx.ParsePlist([]byte(in)); !errors.Is(err, item.ErrLimit) {
			t.Errorf("%.40s: %v", in, err)
		}
	}
	for _, in := range []string{"", "<plist></plist>", "<plist><true/><true/></plist>", "<plist><dict><true/></dict></plist>",
		"<plist><dict><key>a</key></dict></plist>", "<plist><true/></plist><x/>", "<plist><string>a"} {
		if v, err := emlx.ParsePlist([]byte(in)); !errors.Is(err, emlx.ErrPlist) {
			t.Errorf("%q: %v %v", in, v, err)
		}
	}
}

func TestBundleWithoutMessages(t *testing.T) {
	_, err := emlx.NewBundle(fstest.MapFS{"a/b.emlx": {}})
	if !errors.Is(err, emlx.ErrFormat) {
		t.Error(err)
	}
}

func FuzzParsePlist(f *testing.F) {
	full, err := emlx.MarshalPlist(map[string]any{"a": []any{int64(1), 1.5, true, "<&>", []byte{1}, time.Unix(0, 0).UTC()}})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(full)
	f.Fuzz(func(t *testing.T, data []byte) {
		v, err := emlx.ParsePlist(data)
		if err != nil {
			return
		}
		// What was read can be written, and reads the same.
		out, err := emlx.MarshalPlist(v)
		if err != nil || len(out) > 1<<19 {
			return
		}
		again, err := emlx.ParsePlist(out)
		if err != nil {
			t.Fatalf("%q: %v", out, err)
		}
		second, err := emlx.MarshalPlist(again)
		if err != nil || !bytes.Equal(out, second) && !reflect.DeepEqual(v, again) {
			t.Fatalf("%q then %q", out, second)
		}
	})
}

func FuzzMessage(f *testing.F) {
	f.Add(written(f, "Subject: a\n\n", emlx.Info{}))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := emlx.NewMessage(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Raw(); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := m.WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		emlx.Sniff(data, int64(len(data)))
	})
}
