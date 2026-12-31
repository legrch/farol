package filesystem

import (
	"errors"

	"golang.org/x/sys/unix"
)

func openError(err error) error {
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return refusal("WORKSPACE_NOT_FOUND")
	}
	return refusal("WORKSPACE_PATH_REFUSED")
}
func openAtError(err error, stage string) error {
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
		return pathRefusal(stage, permissionDenied)
	}
	return openError(err)
}
func directory(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil { // ENOTDIR also names a refused symlink, not an absent path.
		var s unix.Stat_t
		if unix.Fstatat(parent, name, &s, unix.AT_SYMLINK_NOFOLLOW) == nil && s.Mode&unix.S_IFMT == unix.S_IFLNK {
			return -1, pathRefusal("ancestor", "link_not_supported")
		}
		return -1, openAtError(err, "ancestor")
	}
	return fd, nil
}

func stat(fd int) (unix.Stat_t, error) {
	var s unix.Stat_t
	err := unix.Fstat(fd, &s)
	return s, err
}

func walk(root int, parts []string) (int, error) {
	fd, err := unix.Dup(root)
	if err != nil {
		return -1, refusal("WORKSPACE_PATH_REFUSED")
	}
	unix.CloseOnExec(fd)
	for _, part := range parts {
		child, err := directory(fd, part)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = child
	}
	return fd, nil
}

func regular(parent int, name string) (int, unix.Stat_t, error) {
	var listed unix.Stat_t
	if err := unix.Fstatat(parent, name, &listed, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return -1, listed, openAtError(err, "target")
	}
	if listed.Mode&unix.S_IFMT == unix.S_IFLNK {
		return -1, listed, pathRefusal("target", "link_not_supported")
	}
	if listed.Mode&unix.S_IFMT != unix.S_IFREG {
		return -1, listed, refusal("WORKSPACE_NOT_A_FILE")
	}
	if listed.Nlink != 1 {
		return -1, listed, pathRefusal("target", "hardlink_not_supported")
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, listed, openAtError(err, "target")
	}
	opened, err := stat(fd)
	if err != nil || !stable(listed, opened) || opened.Nlink != 1 {
		unix.Close(fd)
		return -1, listed, refusal("WORKSPACE_RACE_DETECTED")
	}
	return fd, opened, nil
}
