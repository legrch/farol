//go:build darwin || linux

package descriptor

import (
	"os"

	"golang.org/x/sys/unix"
)

// Stat reads the metadata of an open descriptor. On error the returned value
// is whatever the kernel left in it; callers must check the error first.
func Stat(fd int) (unix.Stat_t, error) {
	var s unix.Stat_t
	err := unix.Fstat(fd, &s)
	return s, err
}

// Same reports whether two stats name the same object (device and inode).
func Same(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino
}

// Stable reports whether two stats of the same object show no change: mode,
// owner, link count, size, modification and status-change time all match.
func Stable(a, b unix.Stat_t) bool {
	return Same(a, b) && a.Mode == b.Mode && a.Uid == b.Uid && a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// Private reports whether s is exactly of type kind (unix.S_IFREG,
// unix.S_IFDIR, ...) with permission bits mode (setuid, setgid and sticky
// included), owned by uid and, unless kind is a directory, with a single link.
// A symlink never passes for another kind because lstat-style callers see its
// own type.
func Private(s unix.Stat_t, kind, mode, uid uint32) bool {
	return uint32(s.Mode)&unix.S_IFMT == kind && uint32(s.Mode)&07777 == mode && s.Uid == uid && (kind == unix.S_IFDIR || s.Nlink == 1)
}

// Owned reports whether s belongs to this user and gives nobody else access.
// It judges neither the kind of the object nor the number of its links.
func Owned(s unix.Stat_t) bool {
	return int(s.Uid) == os.Geteuid() && uint32(s.Mode)&0o077 == 0
}

// Plain reports a plain private file: a regular file of one link that belongs to
// this user and gives nobody else access.
func Plain(s unix.Stat_t) bool {
	return uint32(s.Mode)&unix.S_IFMT == unix.S_IFREG && s.Nlink == 1 && Owned(s)
}

// Named returns the open object's metadata only if the given name still
// refers to it. A final symlink never stands in for its target.
func Named(parent int, name string, fd int) (unix.Stat_t, bool) {
	var named unix.Stat_t
	info, err := Stat(fd)
	if err != nil || unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !Same(info, named) {
		return unix.Stat_t{}, false
	}
	return info, true
}
