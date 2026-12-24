//go:build darwin || linux

package durable

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Create makes name in the directory that dir holds open as a new private file:
// exclusively, through no link, with mode 0600 whatever the mask of the process
// is. Where the mode cannot be set, the name is removed again.
func Create(dir int, name string) (*os.File, error) {
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	if err := file.Chmod(0o600); err != nil {
		return nil, errors.Join(err, file.Close(), unix.Unlinkat(dir, name, 0))
	}
	return file, nil
}
