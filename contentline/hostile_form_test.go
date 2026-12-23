package contentline_test

import (
	"strings"
	"testing"

	cl "recursiveai.org/go/onemail/contentline"
)

// A loss names a path, and a component's name can be as long as the file.
func TestLossPathsAreBounded(t *testing.T) {
	name := strings.Repeat("N", 1<<16)
	d, err := cl.Parse([]byte("BEGIN:" + name + "\r\nBEGIN:" + name + "\r\nMixed:1\r\nEND:" + name + "\r\nEND:" + name + "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, jsonLosses := d.JSON()
	_, xmlLosses := d.XCal()
	if len(jsonLosses) == 0 || len(xmlLosses) == 0 {
		t.Fatal("no losses")
	}
	for _, l := range append(jsonLosses, xmlLosses...) {
		if len(l.Name) > 600 {
			t.Errorf("%s: a path of %d bytes", l.Code, len(l.Name))
		}
	}
}

// A CHARSET name no label could be is not looked up again for every value.
func TestLongCharsetNameIsUnknown(t *testing.T) {
	padded := strings.Repeat(" ", 1000) + "utf-8"
	d, err := cl.Parse([]byte("X;CHARSET=\"" + padded + "\";P=a:v\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if defects := d.Defects(); len(defects) != 1 || defects[0].Code != cl.DefectUnknownCharset {
		t.Error(defects)
	}
	if p := d.Root.Property("X"); p == nil || p.Value() != "v" {
		t.Error(p)
	}
}

// FREQ comes first however often a form repeats it.
func TestRepeatedFreqFromJSON(t *testing.T) {
	d, err := cl.FromJSON([]byte(`["vevent",[["rrule",{},"recur",{"count":1,"freq":"DAILY","freq":"WEEKLY"}]],[]]`))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "RRULE:FREQ=WEEKLY;FREQ=DAILY;COUNT=1\r\n") {
		t.Errorf("%q", got)
	}
}
