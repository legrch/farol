//go:build darwin || linux

// Package folder measures the directory at a saved root.
package folder

import (
	"errors"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

// Roots measures the real disk. Its zero value is ready; the fields stand in for
// the two ways of asking it, in a test.
type Roots struct {
	lstat   func(string, *unix.Stat_t) error
	spelled func(string) (string, error)
}

// The automatic resume measures a folder as the folders' owner does.
var (
	_ repo.FolderRoots       = Roots{}
	_ capability.ResumeRoots = Roots{}
)

// proven names the failures which show that the folder is not there.
func proven(err error) error {
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
		return repo.RootGone
	}
	return err
}

func (r Roots) stat(path string) (unix.Stat_t, error) {
	call := unix.Lstat
	if r.lstat != nil {
		call = r.lstat
	}
	var found unix.Stat_t
	return found, proven(call(path, &found))
}

// Identity is the device and inode of the directory at root; a link and
// anything that is no directory are gone.
func (r Roots) Identity(root string) (authority.RootIdentity, error) {
	found, err := r.stat(root)
	if err != nil {
		return authority.RootIdentity{}, err
	}
	if found.Mode&unix.S_IFMT != unix.S_IFDIR {
		return authority.RootIdentity{}, repo.RootGone
	}
	return authority.RootIdentity{Device: strconv.FormatUint(uint64(found.Dev), 10), Inode: strconv.FormatUint(found.Ino, 10)}, nil
}

// Reachable reports that root is its own canonical path. A folder that may not
// be opened, by its mode or by a privacy setting, is still there: then only the
// links on the way are asked about.
func (r Roots) Reachable(root string) error {
	spell := canonical
	if r.spelled != nil {
		spell = r.spelled
	}
	found, err := spell(root)
	switch {
	case errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM):
		return r.linked(root)
	case err != nil:
		return proven(err)
	case found != root:
		return repo.RootGone
	}
	return nil
}

// linked decides without opening whether the path goes through a link: each part
// by lstat, as filepath.EvalSymlinks does.
func (r Roots) linked(root string) error {
	for path := root; ; path = filepath.Dir(path) {
		found, err := r.stat(path)
		if err != nil {
			return err
		}
		if found.Mode&unix.S_IFMT == unix.S_IFLNK {
			return repo.RootGone
		}
		if path == filepath.Dir(path) {
			return nil
		}
	}
}
