// Package walk opens by descriptor, following no link.
package walk

import (
	"errors"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

// OpenError tells a missing path from a refused one.
func OpenError(err error) error {
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return Refusal("WORKSPACE_NOT_FOUND")
	}
	return Refusal("WORKSPACE_PATH_REFUSED")
}

// OpenAtError also names the stage at which the operating system denied the path.
func OpenAtError(err error, stage string) error {
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
		return PathRefusal(stage, PermissionDenied)
	}
	return OpenError(err)
}

// Directory opens one directory below parent.
func Directory(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil { // ENOTDIR also names a refused symlink, not an absent path.
		var s unix.Stat_t
		if unix.Fstatat(parent, name, &s, unix.AT_SYMLINK_NOFOLLOW) == nil && s.Mode&unix.S_IFMT == unix.S_IFLNK {
			return -1, PathRefusal("ancestor", "link_not_supported")
		}
		return -1, OpenAtError(err, "ancestor")
	}
	return fd, nil
}

// Walk opens the directory that parts lead to. Without parts it is a copy of root.
func Walk(root int, parts []string) (int, error) {
	fd, err := unix.Dup(root)
	if err != nil {
		return -1, Refusal("WORKSPACE_PATH_REFUSED")
	}
	unix.CloseOnExec(fd)
	for _, part := range parts {
		child, err := Directory(fd, part)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = child
	}
	return fd, nil
}

// Regular opens a regular file that has one name, and returns it as it was opened.
func Regular(parent int, name string) (int, unix.Stat_t, error) {
	var listed unix.Stat_t
	if err := unix.Fstatat(parent, name, &listed, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return -1, listed, OpenAtError(err, "target")
	}
	if listed.Mode&unix.S_IFMT == unix.S_IFLNK {
		return -1, listed, PathRefusal("target", "link_not_supported")
	}
	if listed.Mode&unix.S_IFMT != unix.S_IFREG {
		return -1, listed, Refusal("WORKSPACE_NOT_A_FILE")
	}
	if listed.Nlink != 1 {
		return -1, listed, PathRefusal("target", "hardlink_not_supported")
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, listed, OpenAtError(err, "target")
	}
	opened, err := descriptor.Stat(fd)
	if err != nil || !Stable(listed, opened) || opened.Nlink != 1 {
		unix.Close(fd)
		return -1, listed, Refusal("WORKSPACE_RACE_DETECTED")
	}
	return fd, opened, nil
}
