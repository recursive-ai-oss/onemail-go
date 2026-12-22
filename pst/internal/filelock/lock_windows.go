package filelock

import (
	"errors"
	"os"
	"syscall"
)

// A writer opens the file sharing it with nobody, which the system enforces.

const errSharingViolation = syscall.Errno(32)

// OpenWriter opens a file to change it, keeping every other writer and, where
// the system can, every reader out until it is closed.
func OpenWriter(name string, flag int) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	mode := uint32(syscall.OPEN_EXISTING)
	switch {
	case flag&(os.O_CREATE|os.O_EXCL) == os.O_CREATE|os.O_EXCL:
		mode = syscall.CREATE_NEW
	case flag&os.O_CREATE != 0:
		mode = syscall.OPEN_ALWAYS
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, mode, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, errSharingViolation) {
			err = ErrLocked
		}
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}

// OpenReader opens a file to read it, failing while a writer has it.
func OpenReader(name string) (*os.File, error) {
	f, err := os.Open(name)
	if errors.Is(err, errSharingViolation) {
		err = &os.PathError{Op: "open", Path: name, Err: ErrLocked}
	}
	return f, err
}
