package sniff

import (
	"testing"
	"testing/fstest"

	"recursiveai.org/go/onemail/item"
)

var cases = []struct {
	data string
	want item.Format
}{
	{"", Unknown},
	{"\nSubject: x\n", Unknown},
	{"From here on, no mail.\n", Unknown},
	{"Subject : x\n", item.FormatEML},
	{"From: a@b\n", item.FormatEML},
	{"From a@b Mon Mar  4 09:00:00 2024\n", item.FormatMbox},
	{"\xEF\xBB\xBF\r\n begin:vcalendar\r\n", item.FormatICS},
	{"BEGIN:VCARD\n", item.FormatVCard},
	{`["vcalendar",[],[]]`, item.FormatJCal},
	{`[["vcard",[]]]`, item.FormatJCard},
	{`<?xml version="1.0"?><!-- c --><icalendar/>`, item.FormatXCal},
	{`<vcards xmlns="urn:ietf:params:xml:ns:vcard-4.0">`, item.FormatXCard},
	{"<html>", Unknown},
	{"!BDN\x00\x00\x00\x00SO", item.FormatOST},
	{"!BDN", item.FormatPST},
	{"\x78\x9F\x3E\x22", item.FormatTNEF},
	{"PK\x03\x04", Unknown},
	{"\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1", CompoundFile},
	{"\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1_\x00_\x00p\x00r\x00o\x00p\x00e\x00r\x00t\x00i\x00e\x00s\x00_\x00v\x00e\x00r\x00s\x00i\x00o\x00n\x001\x00.\x000\x00", item.FormatMSG},
}

func TestBytes(t *testing.T) {
	for _, c := range cases {
		if got := Bytes([]byte(c.data)); got != c.want {
			t.Errorf("%q: %q, want %q", c.data, got, c.want)
		}
	}
}

func TestFS(t *testing.T) {
	file := &fstest.MapFile{Data: []byte("x")}
	for want, fsys := range map[item.Format]fstest.MapFS{
		MaildirFolder:   {"cur/1": file, "new/2": file},
		AppleMailBundle: {"Inbox.mbox/Messages/1.emlx": file},
		Unknown:         {"a.txt": file, "b.dbx": file},
	} {
		if got, err := FS(fsys); err != nil || got != want {
			t.Errorf("%q, want %q (%v)", got, want, err)
		}
	}
}

func TestByName(t *testing.T) {
	for name, want := range map[string]item.Format{"a/b.PST": item.FormatPST, `x\WinMail.dat`: item.FormatTNEF, "a.txt": Unknown} {
		if got := ByName(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
