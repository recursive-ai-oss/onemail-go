package krb5

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const sampleConfig = `# a comment
; another
includedir-is-not-a-section
[libdefaults]
 default_realm = EXAMPLE.TEST
 dns_lookup_kdc = false
 clockskew = 120
 udp_preference_limit = 1
 canonicalize = yes
 permitted_enctypes = aes256-cts-hmac-sha1-96 rc4-hmac aes128-sha2

[realms]
 EXAMPLE.TEST = {
  kdc = kdc1.example.test
  kdc* = "kdc2.example.test:750"
  auth_to_local_names = {
   kdc = not-a-kdc
  }
  admin_server = kdc1.example.test
 }
 OTHER.TEST = {
  kdc = tcp/[2001:db8::1]:88
 }

[domain_realm]
 .example.test = EXAMPLE.TEST
 Host.Other.Test = OTHER.TEST

[logging]
 default = {
 }
`

func TestConfig(t *testing.T) {
	c, err := ParseConfig([]byte(sampleConfig))
	if err != nil {
		t.Fatal(err)
	}
	want := &Config{DefaultRealm: "EXAMPLE.TEST", NoDNSLookupKDC: true, Canonicalize: true, ClockSkew: 2 * time.Minute,
		UDPLimit: 1, EncryptionTypes: []EncryptionType{AES256SHA1, 23, AES128SHA256},
		Realms: map[string][]string{"EXAMPLE.TEST": {"kdc1.example.test", "kdc2.example.test:750"},
			"OTHER.TEST": {"tcp/[2001:db8::1]:88"}},
		DomainRealm: map[string]string{".example.test": "EXAMPLE.TEST", "host.other.test": "OTHER.TEST"}}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("config = %+v", c)
	}
	for host, realm := range map[string]string{"mail.a.example.test.": "EXAMPLE.TEST", "HOST.other.test": "OTHER.TEST",
		"example.test": "", "elsewhere": ""} {
		if got := c.realmFor(host); got != realm {
			t.Errorf("realm of %s = %q", host, got)
		}
	}
	for host, address := range map[string]kdcAddress{
		"a.test":               {"a.test:88", true, true},
		"udp/a.test:750":       {"a.test:750", true, false},
		"tcp/[2001:db8::1]:88": {"[2001:db8::1]:88", false, true},
		"[2001:db8::1]":        {"[2001:db8::1]:88", true, true},
	} {
		if got := parseKDCAddress(host); got != address {
			t.Errorf("%s = %+v", host, got)
		}
	}
	for _, bad := range []string{"}", strings.Repeat("\n", 100)} {
		if _, err := ParseConfig([]byte(bad), WithLimits(Limits{MaxEntries: 50})); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestRefusedOnly(t *testing.T) {
	c, err := ParseConfig([]byte("[libdefaults]\n default_realm = R\n default_tkt_enctypes = arcfour-hmac des3-cbc-sha1\n"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewWithPassword("a", "p", WithConfig(c), WithKDC("R", "127.0.0.1:1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Login(ctx); !errors.Is(err, ErrEncryptionType) {
		t.Errorf("login: %v", err)
	}
	if got := fmt.Sprintf("%v %+v", client, client); strings.Contains(got, " p ") || !strings.Contains(got, "a@R") {
		t.Errorf("printed %q", got)
	}
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "conf.d")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	main := filepath.Join(dir, "krb5.conf")
	// The files include each other; each is read once.
	write(main, "includedir "+sub+"\n[libdefaults]\n default_realm = A\n")
	write(filepath.Join(sub, "b.conf"), "include "+main+"\n[realms]\n A = {\n kdc = one\n }\n")
	write(filepath.Join(sub, "c_d"), "[realms]\n A = {\n kdc = two\n }\n")
	write(filepath.Join(sub, "skipped.bak"), "}\n")
	c, err := LoadConfig(main)
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultRealm != "A" || !slices.Equal(c.Realms["A"], []string{"one", "two"}) {
		t.Errorf("config = %+v", c)
	}
	if _, err := LoadConfig(main, WithLimits(Limits{MaxFileSize: 10})); !errors.Is(err, ErrFormat) {
		t.Errorf("size limit: %v", err)
	}
}

func TestPrincipal(t *testing.T) {
	for text, components := range map[string][]string{
		"alice": {"alice"}, "smtp/mail.test@R": {"smtp", "mail.test"}, `a\/b\@c@R`: {"a/b@c"}, `a\\@R`: {`a\`},
	} {
		p, err := ParsePrincipal(text)
		if err != nil || !slices.Equal(p.Components, components) || p.String() != text {
			t.Errorf("%q = %q, %v", text, p.Components, err)
		}
	}
	for _, bad := range []string{"", "a@", "@R", "a//b", "a@b@c", `a\`} {
		if _, err := ParsePrincipal(bad); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func sampleKeytab() []byte {
	p, _ := ParsePrincipal("alice@EXAMPLE.TEST")
	return writeKeytab(KeytabEntry{Principal: p, Version: 3, Time: time.Unix(1, 0), Key: Key{AES128SHA1, make([]byte, 16)}})
}

func sampleCCache() []byte {
	p, _ := ParsePrincipal("alice@EXAMPLE.TEST")
	return writeCCache(p, time.Second, Credential{Client: p, Server: tgsName(p.Realm, p.Realm),
		Key: Key{AES128SHA1, make([]byte, 16)}, Ticket: []byte{0x61, 0}})
}

func TestFileLimits(t *testing.T) {
	keytab, cache := sampleKeytab(), sampleCCache()
	// Counts and lengths that run past the data.
	huge := binary.BigEndian.AppendUint32([]byte{5, 4, 0, 0, 0, 0, 0, 1}, 0xffffffff)
	for name, data := range map[string][]byte{"component count": huge, "truncated": cache[:len(cache)-1],
		"version 2": {5, 2, 0, 0}, "empty": nil} {
		if _, err := ParseCCache(data); !errors.Is(err, ErrFormat) {
			t.Errorf("cache, %s: %v", name, err)
		}
	}
	for name, data := range map[string][]byte{"record length": {5, 2, 0x7f, 0xff, 0xff, 0xff},
		"hole length": {5, 2, 0x80, 0, 0, 0}, "truncated": keytab[:len(keytab)-1], "version 1": {5, 1}} {
		if _, err := ParseKeytab(data); !errors.Is(err, ErrFormat) {
			t.Errorf("keytab, %s: %v", name, err)
		}
	}
	two := append(slices.Clone(keytab), keytab[10:]...)
	if _, err := ParseKeytab(two, WithLimits(Limits{MaxEntries: 1})); !errors.Is(err, ErrFormat) {
		t.Errorf("keytab entries: %v", err)
	}
	// The settings entry counts too.
	if _, err := ParseCCache(cache, WithLimits(Limits{MaxEntries: 1})); !errors.Is(err, ErrFormat) {
		t.Errorf("cache entries: %v", err)
	}
}

func FuzzParseConfig(f *testing.F) {
	f.Add([]byte(sampleConfig))
	f.Fuzz(func(t *testing.T, data []byte) {
		if c, err := ParseConfig(data); err == nil {
			c.realmFor(string(data[:min(len(data), 100)]))
		}
	})
}

func FuzzParseKeytab(f *testing.F) {
	f.Add(sampleKeytab())
	f.Fuzz(func(t *testing.T, data []byte) { ParseKeytab(data) })
}

func FuzzParseCCache(f *testing.F) {
	f.Add(sampleCCache())
	f.Fuzz(func(t *testing.T, data []byte) { ParseCCache(data) })
}

// FuzzMessage feeds every decoder of network messages.
func FuzzMessage(f *testing.F) {
	k := newKDC(f)
	k.noPreauth = true
	var seen [][]byte
	k.reply = func(q, r []byte) []byte { seen = append(seen, q, r); return r }
	if _, err := k.client(f, "secret").Ticket(ctx, smtpAt); err != nil {
		f.Fatal(err)
	}
	k.mu.Lock()
	for _, m := range seen {
		f.Add(m)
	}
	k.mu.Unlock()
	f.Add((&kdc{}).failure(codeWrongRealm, "R", []byte{0x30, 0}))
	f.Add(negResp(0, oidKerberos, []byte{0x60, 0}, []byte{1}))
	f.Fuzz(func(t *testing.T, data []byte) {
		parseKDCRep(data, msgASRep)
		parseKDCRep(data, msgTGSRep)
		parseEncKDCRep(data)
		parseError(data)
		parsePAData(data)
		parseETypeInfo2(data)
		parseAPRep(data)
		parseEncAPRep(data)
		negTokenResp(data)
	})
}

// FuzzToken feeds an established and a waiting context what a server sends.
func FuzzToken(f *testing.F) {
	key := Key{AES128SHA1, make([]byte, 16)}
	s := &acceptor{key: key}
	f.Add(s.wrap([]byte{1, 0, 0, 0}, false, 0, 3))
	f.Add(s.wrap([]byte("sealed"), true, 3, 0))
	f.Add(s.mic([]byte("m")))
	f.Add(gssFrame(oidKerberos, []byte{2, 0, 0x6f, 0}))
	f.Add(negResp(1, oidKerberos, gssFrame(oidKerberos, []byte{3, 0}), []byte{1}))
	f.Fuzz(func(t *testing.T, data []byte) {
		done := &Context{state: stateDone, key: key}
		done.Unwrap(data)
		done.VerifyMIC([]byte("m"), data)
		for _, state := range []contextState{stateSent, stateMIC} {
			for _, spnego := range []bool{false, true} {
				g := &Context{client: &Client{lock: make(chan struct{}, 1)}, state: state, spnego: spnego, cred: Credential{Key: key}}
				if _, ok, err := g.Step(data); ok && err == nil && state == stateSent {
					t.Fatal("established without proof")
				}
			}
		}
	})
}
