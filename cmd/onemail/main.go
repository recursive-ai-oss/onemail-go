// Command onemail looks into mail files and stores, converts and exports them,
// and recovers deleted or damaged items.
//
//	onemail inspect [--json] [--sizes] [--defects] <file-or-directory>...
//	onemail convert [--to format] [--folder path] [--since date] [--before date] [--no-other-items]
//	                [--add-to-existing] [--mbox-variant name] [--progress] [--json] <input> <output>
//	onemail export  [--format eml|mbox|maildir|ics|vcf] [--folder path] [--no-other-items] [--json] <input> <directory>
//	onemail recover [--format eml|msg] <input> <directory>
//	onemail --version
//
// No command replaces or removes a file that was there before it ran: an
// output file must not exist, and an output directory must be absent or empty.
//
// The exit status is 0 on success, 1 when the run or an item of it failed, 2
// for a usage error and 130 when a store conversion is interrupted.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

const usage = `usage:
  onemail inspect [--json] [--sizes] [--defects] <file-or-directory>...
  onemail convert [--to format] [--folder path] [--since date] [--before date] [--no-other-items]
                  [--add-to-existing] [--mbox-variant name] [--progress] [--json] <input> <output>
  onemail export  [--format eml|mbox|maildir|ics|vcf] [--folder path] [--no-other-items] [--json] <input> <directory>
  onemail recover [--format eml|msg] <input> <directory>
  onemail --version

convert writes an item, or a whole store. The format follows the output name
(.eml .mbox .msg .pst .ics .vcf .jcal .jcard .xcal .xcard .tnef) or --to (or
--format), which maildir and emlx need. vcard means the same as vcf. A store goes into a PST, into one mbox file (an output
name with an extension) or into a directory, its folders kept.
  --folder path        only that folder and those below it
  --since, --before    only items that arrived in the range: 2024-01-31 or
                       2024-01-31T15:04:05Z, --before not included
  --no-other-items     leave out appointments, tasks and contacts, which a mail
                       store otherwise gets as files under _items
  --add-to-existing    add to the PST at the output instead of making one
  --mbox-variant name  mboxrd (the default), mboxo, mboxcl or mboxcl2
  --progress           a line for each item on standard error
export writes a file or folder for every item of a store.

No command replaces a file that exists, and an output directory must be empty;
--add-to-existing is the exception, and leaves the file as it was on failure.
`

// usageError is a mistake in the command line: exit status 2.
type usageError string

func (e usageError) Error() string { return string(e) }

func usagef(format string, a ...any) error { return usageError(fmt.Sprintf(format, a...)) }

// errItems is returned when the run finished but items of it failed.
var errItems = errors.New("some items could not be processed")

func run(args []string, stdout, stderr io.Writer) int {
	err := dispatch(args, stdout, stderr)
	var u usageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &u):
		fmt.Fprintf(stderr, "onemail: %s\n%s", clean(u.Error()), usage)
		return 2
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(stderr, "onemail: interrupted")
		return 130
	default:
		fmt.Fprintf(stderr, "onemail: %s\n", clean(err.Error()))
		return 1
	}
}

func dispatch(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return usagef("no command")
	}
	switch args[0] {
	case "--version", "version":
		fmt.Fprintf(stdout, "onemail %s\n", version())
		return nil
	case "-h", "--help", "help":
		io.WriteString(stdout, usage)
		return nil
	case "inspect":
		return inspectCommand(args[1:], stdout)
	case "convert":
		return convertCommand(args[1:], stdout, stderr)
	case "export":
		return exportCommand(args[1:], stdout)
	case "recover":
		return recoverCommand(args[1:], stdout)
	}
	return usagef("unknown command %q", args[0])
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; strings.HasPrefix(v, "v") {
			return v[1:]
		}
	}
	return "0.0.0-devel"
}

// flags describes the options of a command: a bool target for a switch, a
// string target for an option with a value.
type flags map[string]any

// parse sets the options and returns the other arguments. Options may stand
// anywhere; "--" ends them.
func (f flags) parse(args []string) ([]string, error) {
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(rest, args[i+1:]...), nil
		}
		if len(a) < 2 || a[0] != '-' {
			rest = append(rest, a)
			continue
		}
		name, value, has := strings.Cut(a, "=")
		switch p := f[name].(type) {
		case *bool:
			if has {
				return nil, usagef("%s takes no value", name)
			}
			*p = true
		case *string:
			if !has {
				if i++; i == len(args) || strings.HasPrefix(args[i], "--") {
					return nil, usagef("%s needs a value", name)
				}
				value = args[i]
			}
			*p = value
		default:
			return nil, usagef("unknown option %q", a)
		}
	}
	return rest, nil
}
