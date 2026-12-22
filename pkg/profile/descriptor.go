//go:build darwin || linux

package profile

import (
	"errors"
	"os"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// Native is the implementation of OS on Darwin and on Linux, which is a test
// target: descriptor-relative no-follow opens, the kernel's own spelling of an
// opened directory, stat mapping and checked original closes. Only
// PhysicalPath differs between the two.
type Native struct{}

var _ OS = Native{}

func qualifyNative(binding Binding) (*Qualified, error) {
	return qualify(binding, Native{})
}

// DuplicateComputer duplicates the exact retained Computer descriptor while the
// profile lock also protects its full named-entry and physical-path recheck.
// It never reopens by path. The caller owns closing the returned descriptor.
func (q *Qualified) DuplicateComputer() (int, Root, error) {
	if q == nil || q.owner == nil {
		return -1, Root{}, Fail(Unavailable)
	}
	s := q.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.os.(Native); !ok {
		return -1, Root{}, Fail(Unsupported)
	}
	if err := s.check(); err != nil {
		return -1, Root{}, err
	}
	d := s.directories[s.computer]
	fd, err := unix.FcntlInt(uintptr(d.FD), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return -1, Root{}, Fail(Unavailable)
	}
	return fd, s.root(s.computer), nil
}

func (Native) Uid() uint32 { return uint32(os.Geteuid()) }

func (Native) OpenRoot() (int, error) {
	fd, err := unix.Open("/", OpenFlags, 0)
	return fd, IOFailure(err)
}
func (Native) OpenDirectory(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, OpenFlags, 0)
	return fd, IOFailure(err)
}
func metadata(stat unix.Stat_t) Metadata {
	return Metadata{Device: uint64(stat.Dev), Inode: stat.Ino, UID: stat.Uid, Mode: uint32(stat.Mode)}
}
func (Native) Stat(fd int) (Metadata, error) {
	stat, err := descriptor.Stat(fd)
	return metadata(stat), IOFailure(err)
}
func (Native) StatRoot() (Metadata, error) {
	var stat unix.Stat_t
	err := unix.Lstat("/", &stat)
	return metadata(stat), IOFailure(err)
}
func (Native) StatEntry(parent int, name string) (Metadata, error) {
	var stat unix.Stat_t
	err := unix.Fstatat(parent, name, &stat, unix.AT_SYMLINK_NOFOLLOW)
	return metadata(stat), IOFailure(err)
}
func (Native) Close(fd int) error {
	if unix.Close(fd) != nil {
		return Fail(CleanupUnknown)
	}
	return nil
}

// IOFailure classifies an OS error without retaining its text. Missing children
// and other OS failures supply no usable roots; EINTR, busy, resource limits and
// absence are never retried or repaired here.
func IOFailure(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return Fail(Refused)
	default:
		return Fail(Unavailable)
	}
}
