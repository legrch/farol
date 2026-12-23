//go:build darwin || linux

// Package folder measures the directory at a saved root.
package folder

import (
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

// Roots measures the real disk.
type Roots struct{}

var _ repo.FolderRoots = Roots{}

// Identity is the device and inode of the directory at root; a link and
// anything that is no directory have none.
func (Roots) Identity(root string) (authority.RootIdentity, bool) {
	var found unix.Stat_t
	if unix.Lstat(root, &found) != nil || found.Mode&unix.S_IFMT != unix.S_IFDIR {
		return authority.RootIdentity{}, false
	}
	return authority.RootIdentity{Device: strconv.FormatUint(uint64(found.Dev), 10), Inode: strconv.FormatUint(found.Ino, 10)}, true
}

// Reachable reports that root is its own canonical path.
func (Roots) Reachable(root string) bool {
	found, err := canonical(root)
	return err == nil && found == root
}
