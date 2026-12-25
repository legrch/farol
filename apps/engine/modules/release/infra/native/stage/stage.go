//go:build unix

// Package stage keeps archives in the private folder of one download. The
// folder, its mode, the names in it and what a file is after each end are those
// of the desktop's own transport, so its records and its recovery read them
// alike. Nothing here removes a file: a file that is given up is emptied, and
// only through a descriptor shown to be that very file.
package stage

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

const folder = "github-updates"

// system is the steps that a test can make fail.
type system struct {
	mkdirat  func(int, string, uint32) error
	openat   func(int, string, int, uint32) (int, error)
	write    func(int, []byte) (int, error)
	read     func(int, []byte, int64) (int, error)
	truncate func(int, int64) error
	sync     func(*os.File) error
	close    func(*os.File) error
}

// Stage is the disk behind archive downloads.
type Stage struct{ system system }

var _ client.ArchiveStage = (*Stage)(nil)

// New uses the disk of this machine.
func New() *Stage {
	return &Stage{system: system{
		mkdirat: unix.Mkdirat, openat: unix.Openat, write: unix.Write, read: unix.Pread,
		truncate: unix.Ftruncate, sync: (*os.File).Sync, close: (*os.File).Close,
	}}
}

// interrupted repeats a system call a signal cut short, before it did anything.
func interrupted[T any](call func() (T, error)) (T, error) {
	for {
		value, err := call()
		if err != unix.EINTR {
			return value, err
		}
	}
}

func full(err error) bool { return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) }

// fault is a failure of the folder: no room, or this Mac's own.
func fault(err error) error {
	if full(err) {
		return download.Refuse(selection.DiskFull, download.ReasonDisk)
	}
	return download.Refuse(selection.StageUnavailable, download.ReasonState)
}

// Create makes the folder when it is not there, and in it a new file that
// nothing else can have opened.
func (s *Stage) Create(root string) (client.ArchiveFile, error) {
	parent, err := Private(root)
	if err != nil {
		return nil, fault(err)
	}
	// Closing a directory that was only read says nothing about the file.
	defer func() { _ = parent.Close() }()
	if err := s.system.mkdirat(int(parent.Fd()), folder, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, fault(err)
	}
	path := filepath.Join(root, folder)
	directory, err := Private(path)
	if err != nil {
		return nil, fault(err)
	}
	name := handleName()
	fd, err := interrupted(func() (int, error) {
		return s.system.openat(int(directory.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	})
	if err != nil {
		_ = directory.Close()
		return nil, fault(err)
	}
	return &archive{
		system: s.system, path: path, name: name, directory: directory,
		file: os.NewFile(uintptr(fd), filepath.Join(path, name)), digest: newDigest(),
	}, nil
}

// handleName is a random UUID of version 4, the only form of name recovery
// takes for an archive.
func handleName() string {
	var id [16]byte
	// crypto/rand never fails: it ends the process instead.
	_, _ = rand.Read(id[:])
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x.zip", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// Private opens a directory that only this user can enter, at a path without a
// link in it.
func Private(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return nil, unix.EINVAL
	}
	if real, err := filepath.EvalSymlinks(path); err != nil {
		return nil, err
	} else if real != path {
		return nil, unix.ELOOP
	}
	fd, err := interrupted(func() (int, error) {
		return unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	})
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(fd), path)
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&0o077 != 0 || int(info.Uid) != os.Getuid() {
		_ = directory.Close()
		return nil, errors.Join(unix.EACCES, err)
	}
	return directory, nil
}
