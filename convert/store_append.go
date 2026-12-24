package convert

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

// WithAddToExisting makes a conversion to [item.FormatPST] add to the Unicode PST
// at the destination instead of making a new one. Items go into the folders of
// the same names, compared without regard to case, below the store's own
// folder for them, whatever that is called; folders that are missing are made.
// Nothing already in the store is replaced.
//
// The store is edited with [pst.OpenEditor] in a copy beside it, which takes its
// place when the conversion completes: after an error or cancellation the
// file is as it was. The disk needs room for the copy. A damaged store, an
// ANSI PST and an OST are refused, as [pst.OpenEditor] refuses them.
func WithAddToExisting() Option { return func(c *config) { c.store.addToExisting = true } }

// appendSink adds to an existing PST.
type appendSink struct {
	c    *config
	dst  string // with links followed
	mode fs.FileMode
	// lock holds the original open, so that no editor changes it under the
	// copy.
	lock *pst.Store
	root ndb.NID // the folder that holds the user's folders

	work     string
	ed       *pst.Editor
	children map[ndb.NID]map[string]ndb.NID // by folded name
}

func (c *config) newAppendSink(destination string) (Sink, error) {
	dst, err := filepath.EvalSymlinks(destination)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(dst)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a file", ErrDestination, destination)
	}
	// Refuse now, before anything is read, what cannot be edited.
	ed, err := pst.OpenEditor(dst)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDestination, err)
	}
	if err := ed.Close(); err != nil {
		return nil, err
	}
	store, err := pst.Open(dst)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDestination, err)
	}
	id, ok := userFolders(store)
	if !ok {
		store.Close()
		return nil, fmt.Errorf("%w: %s names no folder for the user's folders", ErrDestination, destination)
	}
	return &appendSink{c: c, dst: dst, mode: info.Mode().Perm(), lock: store, root: id}, nil
}

// userFolders is the folder a store names as the top of its user's folders
// (PidTagIpmSubTreeEntryId). The last four bytes of an entry identifier of a
// store are the node (MS-PST section 2.4.3.2).
func userFolders(s *pst.Store) (ndb.NID, bool) {
	id, ok := s.Properties().Binary(mapi.ID(0x35E0))
	if !ok || len(id) < 4 {
		return 0, false
	}
	nid := ndb.NID(binary.LittleEndian.Uint32(id[len(id)-4:]))
	_, ok = s.Folder(nid)
	return nid, ok
}

func (s *appendSink) start() error {
	if s.ed != nil {
		return nil
	}
	work, err := workDir(s.dst)
	if err != nil {
		return err
	}
	s.work = work
	copied := filepath.Join(work, "store.pst")
	in, err := os.Open(s.dst)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(copied, os.O_WRONLY|os.O_CREATE|os.O_EXCL, s.mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(copied, s.mode); err != nil {
		return err
	}
	s.ed, err = pst.OpenEditor(copied)
	s.children = map[ndb.NID]map[string]ndb.NID{}
	return err
}

// child finds or makes the folder of a name under parent.
func (s *appendSink) child(parent ndb.NID, name, class string) (ndb.NID, error) {
	if name == "" {
		name = "_"
	}
	names := s.children[parent]
	if names == nil {
		info, err := s.ed.Folder(parent)
		if err != nil {
			return 0, err
		}
		names = map[string]ndb.NID{}
		for _, id := range info.Subfolders {
			sub, err := s.ed.Folder(id)
			if err != nil {
				return 0, err
			}
			if _, taken := names[fold(sub.Name)]; !taken && !sub.Search {
				names[fold(sub.Name)] = id
			}
		}
		s.children[parent] = names
	}
	if id, ok := names[fold(name)]; ok {
		return id, nil
	}
	id, err := s.ed.CreateFolder(parent, name, class)
	if err != nil {
		return 0, err
	}
	names[fold(name)] = id
	return id, nil
}

func (s *appendSink) Write(_ context.Context, e *StoreEntry) (string, error) {
	if e.Message == nil {
		return "", skipped(errors.New("convert: an entry without properties"))
	}
	if err := s.start(); err != nil {
		return "", err
	}
	at, first := s.root, 0
	if e.ipm {
		first = 1
	}
	for i := first; i < len(e.Folder); i++ {
		class := ""
		if i < len(e.classes) {
			class = e.classes[i]
		}
		if class == "" && i == len(e.Folder)-1 {
			class = containerClass(e.Message.Class())
		}
		var err error
		if at, err = s.child(at, e.Folder[i], class); err != nil {
			return "", err
		}
	}
	before := len(s.ed.Defects())
	if _, err := s.ed.AddMessage(at, e.Message); err != nil {
		// The editor takes back an operation that fails. If it cannot, Commit
		// fails and the store stays as it was.
		return "", skipped(err)
	}
	writingLosses(e, s.ed.Defects()[before:])
	return strings.Join(e.Folder, "/"), nil
}

func (s *appendSink) Commit() error {
	if s.ed == nil {
		return nil // nothing to add
	}
	if err := s.ed.Commit(); err != nil {
		return err
	}
	if err := s.ed.Close(); err != nil {
		return err
	}
	if err := s.release(); err != nil {
		return err
	}
	beforeReplace()
	return os.Rename(filepath.Join(s.work, "store.pst"), s.dst)
}

// beforeReplace lets a test stop between the two steps that complete an
// addition: the copy is committed, the original is still in place.
var beforeReplace = func() {}

func (s *appendSink) release() error {
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	return err
}

func (s *appendSink) Close() error {
	err := s.release()
	if s.ed != nil {
		// What was not committed is dropped with the copy.
		if cerr := s.ed.Close(); err == nil {
			err = cerr
		}
		s.ed = nil
	}
	if s.work != "" {
		if rerr := os.RemoveAll(s.work); err == nil {
			err = rerr
		}
		s.work = ""
	}
	return err
}

// writingLosses reports what writing an item into a PST added, changed or
// left out.
func writingLosses(e *StoreEntry, defects []item.Defect) {
	for _, d := range defects {
		kind := item.LossApproximated
		switch d.Code {
		case pst.DefectPropertyAdded:
			kind = item.LossInternal
		case mapi.DefectRecipientsIncomplete:
			kind = item.LossDropped
		}
		e.Losses = append(e.Losses, item.Loss{Family: item.FamilyMAPI, Name: d.File, Kind: kind, Code: d.Code,
			Reason: "added, changed or left out in writing the PST"})
	}
}
