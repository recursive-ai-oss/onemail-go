package main

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDocsCommands runs the commands of the guide, in order, on small files.
func TestDocsCommands(t *testing.T) {
	guide, err := os.ReadFile("../../docs/guide.md")
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	command := func(args ...string) {
		var out, errs bytes.Buffer
		if status := run(args, &out, &errs); status != 0 {
			t.Errorf("onemail %s: status %d: %s", strings.Join(args, " "), status, errs.String())
		}
	}
	if err := os.WriteFile("message.eml", []byte("From: ann@example.com\r\nSubject: Lunch\r\n\r\nNoon?\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("mail.mbox", []byte("From ann@example.com Mon Mar  4 09:00:00 2024\n"+
		"Date: Mon, 4 Mar 2024 09:00:00 +0000\nSubject: Minutes\n\nAttached.\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	command("convert", "mail.mbox", "archive.pst")
	data, err := os.ReadFile("archive.pst")
	if err != nil {
		t.Fatal(err)
	}
	clear(data[:512])
	if err := os.WriteFile("damaged.pst", data, 0o600); err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, block := range regexp.MustCompile("(?ms)^```sh\r?\n(.*?)^```").FindAllStringSubmatch(string(guide), -1) {
		for _, line := range strings.Split(block[1], "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if fields[0] != "onemail" {
				t.Errorf("not a onemail command: %s", line)
				continue
			}
			command(fields[1:]...)
			ran++
		}
	}
	if ran == 0 {
		t.Error("the guide has no commands")
	}
}
