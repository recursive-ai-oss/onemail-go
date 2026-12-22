package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/mbox"
)

// storeTargets are the names of the command line for the targets of a store
// conversion, where the two differ.
var storeTargets = map[string]convert.Target{"emlx": convert.TargetAppleMail, "vcf": convert.TargetVCard}

var mboxVariants = map[string]mbox.Variant{
	"mboxo": mbox.VariantMboxo, "mboxrd": mbox.VariantMboxrd, "mboxcl": mbox.VariantMboxcl, "mboxcl2": mbox.VariantMboxcl2,
}

type storeOptions struct {
	folder, since, before, variant string
	noOther, add, progress         bool
}

// options turns the command line into those of the conversion.
func (o storeOptions) options(to string) ([]convert.Option, error) {
	var out []convert.Option
	if o.folder != "" {
		out = append(out, convert.WithFolder(o.folder))
	}
	if o.noOther {
		out = append(out, convert.WithoutOtherItems())
	}
	if o.add {
		if to != "pst" {
			return nil, usagef("--add-to-existing is for a PST")
		}
		out = append(out, convert.WithAddToExisting())
	}
	if o.variant != "" {
		v, ok := mboxVariants[o.variant]
		if !ok || to != "mbox" {
			return nil, usagef("--mbox-variant is mboxo, mboxrd, mboxcl or mboxcl2, for mbox output")
		}
		out = append(out, convert.WithMboxVariant(v))
	}
	var from, until time.Time
	for _, d := range []struct {
		name, value string
		to          *time.Time
	}{{"--since", o.since, &from}, {"--before", o.before, &until}} {
		if d.value == "" {
			continue
		}
		t, err := time.Parse(time.DateOnly, d.value)
		if err != nil {
			if t, err = time.Parse(time.RFC3339, d.value); err != nil {
				return nil, usagef("%s takes a date, as 2024-01-31, or a time, as 2024-01-31T15:04:05Z", d.name)
			}
		}
		*d.to = t
	}
	if !from.IsZero() || !until.IsZero() {
		out = append(out, convert.WithDateRange(from, until))
	}
	return out, nil
}

// convertStore converts a whole store, or adds to one. An interrupt stops it
// between two items, leaving no partial file.
func convertStore(input, output, to string, opts []convert.Option, progress io.Writer, r *report) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A second interrupt ends the program at once.
	context.AfterFunc(ctx, stop)
	target := convert.Target(to)
	if t, ok := storeTargets[to]; ok {
		target = t
	}
	opts = append(opts, convert.WithProgress(func(res convert.StoreResult) {
		outcome := "written"
		if res.Skipped != "" {
			outcome = string(res.Skipped)
		}
		r.item(res.Subject, outcome)
		if progress != nil {
			line := fmt.Sprintf("%d %s [%s] %s", res.Index+1, outcome, strings.Join(res.Folder, "/"), res.Subject)
			fmt.Fprintln(progress, clean(line))
		}
	}))
	sum, err := convert.Store(ctx, input, output, target, opts...)
	// The totals are written for a run that stopped too.
	return errors.Join(err, r.total(sum))
}

// total takes over the counts of a store conversion and writes them.
func (r *report) total(sum convert.StoreReport) error {
	r.read, r.done = sum.Read, sum.Written
	for reason, n := range sum.SkippedBy {
		r.skipped[string(reason)] = n
	}
	for _, name := range slices.Sorted(maps.Keys(sum.Folders)) {
		if n := sum.Folders[name].Written; n > 0 {
			r.folders = append(r.folders, folderCount{Name: name, Count: n})
		}
	}
	r.lossy = sum.WithContentLoss
	for _, l := range sum.Losses {
		r.losses = append(r.losses, lossCount{string(l.Family), string(l.Code), l.Kind.String(), l.Items, l.Example})
	}
	for _, d := range sum.Defects {
		r.defects = append(r.defects, string(d.Code))
	}
	for _, e := range sum.Errors {
		r.problems = append(r.problems, e.Error())
	}
	return r.finish()
}
