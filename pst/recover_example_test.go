package pst_test

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst"
)

// Recover what a store with a destroyed header still holds.
func ExampleNewRecovery() {
	data, err := os.ReadFile("testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	clear(data[:512])
	r, err := pst.NewRecovery(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	count := map[item.RecoveryStatus]int{}
	for it, err := range r.Items() {
		if err != nil {
			log.Fatal(err)
		}
		count[it.Status]++
	}
	fmt.Println(r.HeaderUsable(), r.IndexRebuilt(), count[item.RecoveredOrphaned], count[item.RecoveredLive])
	// Output:
	// false true 36 0
}

// Write what recovery finds, deleted items included, into a new store.
func ExampleRecovery_RepairTo() {
	r, err := pst.OpenRecovery("testdata/outlook-ansi.pst", pst.WithForensic())
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	dir, err := os.MkdirTemp("", "repair")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	report, err := r.RepairTo(filepath.Join(dir, "repaired.pst"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(report.Written > 0, report.Failed, report.ANSISource)
	// Output:
	// true 0 true
}
