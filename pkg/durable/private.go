//go:build darwin || linux

package durable

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// ErrForeign refuses what stands where a private directory should be: something
// that is no directory, a link, or the directory of another user.
var ErrForeign = errors.New("durable: not a directory of this user")

// ErrUnsynced says that Make made what was missing, and could not prove that it
// lasts.
var ErrUnsynced = errors.New("durable: a new directory is not synced")

// Make makes the missing levels of path with mode 0700 and makes them durable.
// What was there before is neither changed nor judged.
func Make(path string) error {
	return missing(path, Directory)
}

// missing is Make with the sync of one directory's names given.
func missing(path string, sync func(string) error) error {
	made := absent(path)
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	if err := persist(made, sync); err != nil {
		return errors.Join(ErrUnsynced, err)
	}
	return nil
}

// Private sees to it that path is a directory of this user that nobody else can
// reach. Missing levels are made with mode 0700 and made durable. The access of
// others is taken back from the last level only; nothing above the last level
// that was there before is changed. What is no directory of this user is refused
// with ErrForeign and left as it is. Every other failure is returned as it is.
func Private(path string) error {
	return private(path, Directory)
}

// private is Private with the sync of one directory's names given.
func private(path string, sync func(string) error) error {
	made := absent(path)
	// A failure to make the directory counts only if it cannot be opened.
	making := os.MkdirAll(path, 0o700)
	err := tighten(path)
	switch {
	case errors.Is(err, ErrForeign):
		return err
	case err != nil && making != nil:
		return errors.Join(making, err)
	case err != nil:
		return err
	}
	return persist(made, sync)
}

// tighten opens the directory at path through no link, judges what it opened and
// takes back the access of others there.
func tighten(path string) error {
	directory, err := os.OpenFile(path, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		// A link, a file or the closed directory of another user is not opened.
		var found unix.Stat_t
		if unix.Lstat(path, &found) == nil && !ours(found) {
			return ErrForeign
		}
		return err
	}
	info, err := descriptor.Stat(int(directory.Fd()))
	switch {
	case err != nil:
	case !ours(info):
		err = ErrForeign
	case info.Mode&0o077 != 0:
		err = unix.Fchmod(int(directory.Fd()), 0o700)
	}
	if closed := directory.Close(); err == nil {
		err = closed
	}
	return err
}

func ours(info unix.Stat_t) bool {
	return uint32(info.Mode)&unix.S_IFMT == unix.S_IFDIR && int(info.Uid) == os.Geteuid()
}

// absent is the levels of path that are not there, the topmost first.
func absent(path string) []string {
	var levels []string
	for level := filepath.Clean(path); level != filepath.Dir(level); level = filepath.Dir(level) {
		if _, err := os.Lstat(level); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		levels = append(levels, level)
	}
	slices.Reverse(levels)
	return levels
}

// persist makes the made levels durable: it syncs the directory above the
// topmost one, which may be reached through a link, and every made level above
// the last.
func persist(made []string, sync func(string) error) error {
	if len(made) == 0 {
		return nil
	}
	above, err := filepath.EvalSymlinks(filepath.Dir(made[0]))
	if err != nil {
		return err
	}
	for _, directory := range append([]string{above}, made[:len(made)-1]...) {
		if err := sync(directory); err != nil {
			return err
		}
	}
	return nil
}
