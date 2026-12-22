//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package filelock

import (
	"errors"
	"os"
	"syscall"
)

// lock takes an advisory lock on an open file, shared for readers and exclusive
// for a writer, held until the file is closed.
func lock(f *os.File, exclusive bool) error {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	for {
		err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		switch {
		case err == syscall.EINTR:
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return &os.PathError{Op: "lock", Path: f.Name(), Err: ErrLocked}
		case err != nil && exclusive:
			return &os.PathError{Op: "lock", Path: f.Name(), Err: err}
		}
		// A reader goes on where the file system has no locks.
		return nil
	}
}

// OpenWriter opens a file to change it, keeping every other writer and, where
// the system can, every reader out until it is closed.
func OpenWriter(name string, flag int) (*os.File, error) {
	f, err := os.OpenFile(name, flag, 0o666)
	if err != nil {
		return nil, err
	}
	if err := lock(f, true); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// OpenReader opens a file to read it, failing while a writer has it.
func OpenReader(name string) (*os.File, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	if err := lock(f, false); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
