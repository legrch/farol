//go:build darwin || linux

package socket

import (
	"os"
	"path/filepath"
	"syscall"
)

// fileIdentity is one file's device and inode. No file has the zero value.
type fileIdentity struct {
	device uint64
	inode  uint64
}

func safeRoot(path string, info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && real == path
}

func safeSocket(info os.FileInfo) bool {
	if info == nil || info.Mode()&os.ModeSocket == 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Getuid()) && stat.Nlink == 1
}

func (s *Listener) pathsCurrent() bool {
	root, err := os.Lstat(s.root)
	if err != nil || !safeRoot(s.root, root) || !os.SameFile(s.rootInfo, root) {
		return false
	}
	socket, err := os.Lstat(s.config.path)
	return err == nil && safeSocket(socket) && os.SameFile(s.socketInfo, socket)
}

// stickyRoot reports a shared directory only root may replace entries of: a
// real directory, owned by root, with the sticky bit.
func stickyRoot(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode()&os.ModeSticky == 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}
