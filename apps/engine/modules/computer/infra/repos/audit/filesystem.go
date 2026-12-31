//go:build darwin || linux

package audit

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

var (
	errDirectory = errors.New("the operations directory is not private")
	errFile      = errors.New("an operations file is not private")
)

// owned reports that a file is a regular, singly linked file of this user.
func owned(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && stat.Nlink == 1 && int(stat.Uid) == os.Getuid()
}

// validate refuses a directory that is not this user's private one. It takes no
// access back: a directory somebody opened up is not the log's to repair.
func (r *Repository) validate() error {
	info, err := os.Lstat(r.directory)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || int(stat.Uid) != os.Getuid() || info.Mode().Perm() != 0o700 {
		return errDirectory
	}
	return nil
}

func (r *Repository) prepare() error {
	if err := os.MkdirAll(r.directory, 0o700); err != nil {
		return err
	}
	return r.validate()
}

func (r *Repository) path(name string) string {
	return filepath.Join(r.directory, name)
}

// open judges the opened file, never the name it was opened by. It does not
// block, so that a pipe in a file's place is refused and not waited for.
func (r *Repository) open(name string, flags int) (*os.File, fs.FileInfo, error) {
	file, err := r.openFile(r.path(name), flags|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && (!owned(info) || info.Mode().Perm() != 0o600) {
		err = errFile
	}
	if err != nil {
		return nil, nil, errors.Join(err, file.Close())
	}
	return file, info, nil
}

// replace swaps a whole file in, so that no reader sees a part of it.
func (r *Repository) replace(name string, data []byte) (err error) {
	temporary := r.NewID() + ".tmp"
	file, _, err := r.open(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	defer func() {
		if removed := os.Remove(r.path(temporary)); removed != nil && !errors.Is(removed, fs.ErrNotExist) {
			err = errors.Join(err, removed)
		}
	}()
	if err := errors.Join(r.write(file, data), r.sync(file), file.Close()); err != nil {
		return err
	}
	return os.Rename(r.path(temporary), r.path(name))
}
