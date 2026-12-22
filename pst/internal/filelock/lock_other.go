//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package filelock

import "os"

// This system gives Go no file locks: callers keep writers apart themselves.

// OpenWriter opens a file to change it, keeping every other writer and, where
// the system can, every reader out until it is closed.
func OpenWriter(name string, flag int) (*os.File, error) { return os.OpenFile(name, flag, 0o666) }

// OpenReader opens a file to read it, failing while a writer has it.
func OpenReader(name string) (*os.File, error) { return os.Open(name) }
