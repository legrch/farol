//go:build darwin || linux

package filesystem

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/task/domain"

	"golang.org/x/sys/unix"
)

// Metadata requires a canonical path without symlinks in any component.
func Metadata(p string) (os.FileInfo, *syscall.Stat_t, error) {
	if !Canonical(p) {
		return nil, nil, domain.ErrIdentity
	}
	st, err := os.Lstat(p)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return nil, nil, domain.ErrIdentity
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil || real != p {
		return nil, nil, domain.ErrIdentity
	}
	native, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, nil, domain.ErrIdentity
	}
	return st, native, nil
}

// Stamp excludes access time: reading a file can change it. Change
// time, modification time, ownership, link count and identity remain binding.
type Stamp struct {
	Device, Inode, links uint64
	Size                 int64
	Mode, UID, GID       uint32
	modified, Changed    unix.Timespec
}

// Identity captures the file attributes used to detect a change during a read.
func Identity(s unix.Stat_t) Stamp {
	return Stamp{uint64(s.Dev), uint64(s.Ino), uint64(s.Nlink), s.Size, uint32(s.Mode), s.Uid, s.Gid, s.Mtim, s.Ctim}
}
