package krb5

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultCacheName(t *testing.T) {
	for _, c := range []struct {
		env, configured string
		uid             int
		want            string
	}{
		{"", "", 1000, "/tmp/krb5cc_1000"},
		{"FILE:/a/b", "/ignored", 1000, "/a/b"},
		{"/a:b", "", 1000, "/a:b"},
		{`C:\a`, "", -1, `C:\a`},
		{"", "FILE:/run/%{uid}/cc%{null}", 7, "/run/7/cc"},
		{"", "", -1, ""},
		{"KCM:", "", 1000, ""},
		{"", "KEYRING:persistent:%{uid}", 1000, ""},
		{"", "%{LOCAL_APPDATA}/cc", 1000, ""},
	} {
		got, err := defaultCacheName(c.env, c.configured, c.uid)
		if got != c.want || (c.want == "") != errors.Is(err, ErrNoCredential) {
			t.Errorf("%q %q %d: %q, %v", c.env, c.configured, c.uid, got, err)
		}
	}
}

func TestLoadDefaultConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := write("first", "[libdefaults]\n default_realm = ONE\n[realms]\n ONE = {\n  kdc = a\n }\n")
	second := write("second", "[libdefaults]\n default_realm = TWO\n default_ccache_name = /c\n"+
		"[realms]\n ONE = {\n  kdc = b\n }\n TWO = {\n  kdc = c\n }\n")
	none := filepath.Join(dir, "none")
	t.Setenv("KRB5_CONFIG", none+string(os.PathListSeparator)+first+string(os.PathListSeparator)+second)
	c, err := LoadDefaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultRealm != "ONE" || c.DefaultCCacheName != "/c" || c.Realms["ONE"][0] != "a" ||
		len(c.Realms["ONE"]) != 1 || c.Realms["TWO"][0] != "c" {
		t.Errorf("merged: %+v", c)
	}
	t.Setenv("KRB5_CONFIG", none)
	if _, err := LoadDefaultConfig(); !errors.Is(err, fs.ErrNotExist) {
		t.Error("no file:", err)
	}
}

// cacheFile builds a version 4 credential cache holding one ticket.
func cacheFile(t *testing.T, end time.Time) string {
	u32 := binary.BigEndian.AppendUint32
	data := func(b []byte, s string) []byte { return append(u32(b, uint32(len(s))), s...) }
	principal := func(b []byte, names ...string) []byte {
		b = u32(u32(b, 1), uint32(len(names)))
		for _, n := range append([]string{"EXAMPLE.COM"}, names...) {
			b = data(b, n)
		}
		return b
	}
	b := []byte{5, 4, 0, 0}
	b = principal(b, "alice")
	b = principal(principal(b, "alice"), "krbtgt", "EXAMPLE.COM")
	b = data(append(b, 0, 18), string(make([]byte, 32)))
	for _, at := range []time.Time{end.Add(-time.Hour), end.Add(-time.Hour), end, end} {
		b = u32(b, uint32(at.Unix()))
	}
	b = u32(u32(u32(append(b, 0), 0), 0), 0)
	b = data(data(b, "ticket"), "")
	path := filepath.Join(t.TempDir(), "cache")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNewFromDefaultCache(t *testing.T) {
	t.Setenv("KRB5_CONFIG", "")
	t.Setenv("KRB5CCNAME", "FILE:"+cacheFile(t, time.Now().Add(time.Hour)))
	c, err := NewFromDefaultCache(WithConfig(&Config{}))
	if err != nil || c.Principal().String() != "alice@EXAMPLE.COM" {
		t.Fatal(c, err)
	}
	t.Setenv("KRB5CCNAME", cacheFile(t, time.Now().Add(-time.Minute)))
	if _, err := NewFromDefaultCache(); !errors.Is(err, ErrExpired) || !errors.Is(err, ErrNoCredential) {
		t.Error("expired:", err)
	}
	t.Setenv("KRB5CCNAME", filepath.Join(t.TempDir(), "none"))
	if _, err := NewFromDefaultCache(); !errors.Is(err, ErrNoCredential) || !errors.Is(err, fs.ErrNotExist) {
		t.Error("no cache:", err)
	}
}
