// Package config owns the Codex file and the remnants of legacy writes.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

const created = ".farol-created"

var backups = []string{".farol-backup", ".farol-selection-backup"}

type File struct {
	path           string
	dir            *os.File
	missing        bool
	exchange, move func(int, string, int, string) error
}

func Open(path string) *File {
	return &File{path: path, exchange: descriptor.Exchange, move: descriptor.MoveNew}
}

func (f *File) Close() {
	if f.dir != nil {
		f.dir.Close()
		f.dir = nil
	}
	f.missing = false
}

func (f *File) pin() error {
	if f.dir != nil || f.missing {
		return nil
	}
	if f.path == "" {
		return os.ErrInvalid
	}
	parent := filepath.Dir(f.path)
	var err error
	// Preview permits the account's .codex link for dotfiles checkouts.
	if filepath.Base(parent) == ".codex" {
		f.dir, err = os.Open(parent)
	} else {
		root := filepath.Dir(parent)
		private := filepath.Base(parent) == "codex-home"
		if private {
			root = filepath.Dir(root)
		}
		f.dir, err = os.Open(root)
		if err == nil && private {
			f.dir, err = descend(f.dir, filepath.Base(filepath.Dir(parent)))
		}
		if err == nil {
			f.dir, err = descend(f.dir, filepath.Base(parent))
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		f.missing = true
		return nil
	}
	return err
}

func descend(parent *os.File, name string) (*os.File, error) {
	defer parent.Close()
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		var stat unix.Stat_t
		if unix.Fstatat(int(parent.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW) == nil && stat.Mode&unix.S_IFMT == unix.S_IFLNK {
			return nil, config.ErrLink
		}
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (f *File) Read() (repo.ConfigFile, error) {
	if err := f.pin(); err != nil || f.missing {
		return repo.ConfigFile{}, err
	}
	current, _, err := read(int(f.dir.Fd()), filepath.Base(f.path))
	return current, err
}

func read(dir int, name string) (repo.ConfigFile, os.FileMode, error) {
	var empty repo.ConfigFile
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return empty, 0, nil
	}
	if errors.Is(err, unix.ELOOP) {
		return empty, 0, config.ErrLink
	}
	if err != nil {
		return empty, 0, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	info, err := descriptor.Stat(fd)
	if err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG {
		return empty, 0, os.ErrInvalid
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return empty, 0, err
	}
	after, ok := descriptor.Named(dir, name, fd)
	if !ok || !descriptor.Stable(info, after) {
		return empty, 0, config.ErrChanged
	}
	return snapshot(info, string(data)), os.FileMode(info.Mode).Perm(), nil
}

func snapshot(info unix.Stat_t, text string) repo.ConfigFile {
	// A rename changes ctime. Compare the displaced inode, contents and
	// metadata that survive a rename, including the original permissions.
	version := fmt.Sprintf("%d:%d:%d:%d:%d:%d:%d:%d", info.Dev, info.Ino, info.Size, info.Mtim.Nano(), info.Mode, info.Uid, info.Gid, info.Nlink)
	return repo.ConfigFile{Text: text, Version: version}
}

func (f *File) Save(before repo.ConfigFile, text string) error {
	if f.dir == nil || before.Version == "" {
		return config.ErrChanged
	}
	dir, name := int(f.dir.Fd()), filepath.Base(f.path)
	now, mode, err := read(dir, name)
	if err != nil {
		return err
	}
	if now != before {
		return config.ErrChanged
	}
	if text == "" {
		marker, _, err := read(dir, name+created)
		if err != nil {
			return os.ErrInvalid
		}
		if marker.Version != "" {
			return f.remove(name, before, marker)
		}
	}
	return f.replace(name, before, text, mode)
}

func (f *File) Backups(clean func(string) (string, error)) error {
	if err := f.pin(); err != nil || f.missing {
		return err
	}
	var first error
	for _, suffix := range backups {
		name := filepath.Base(f.path) + suffix
		old, _, err := read(int(f.dir.Fd()), name)
		if errors.Is(err, config.ErrLink) {
			continue
		}
		if err == nil && old.Version != "" {
			var text string
			text, err = clean(old.Text)
			if err == nil && text != old.Text {
				err = f.replace(name, old, text, 0600)
			}
		}
		if first == nil {
			first = err
		}
	}
	return first
}

// Only verified objects may be discarded here. A failed verification leaves
// the private directory intact, outside the legacy temporary-file sweep.
func (f *File) stage(operation func(int, int) error) error {
	uuid, err := (id.Random{}).New()
	if err != nil {
		return err
	}
	dir := int(f.dir.Fd())
	name := "." + filepath.Base(f.path) + "." + uuid + ".stage"
	if err := unix.Mkdirat(dir, name, 0700); err != nil {
		return err
	}
	stage, err := unix.Openat(dir, name, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(stage)
	info, ok := descriptor.Named(dir, name, stage)
	if !ok || !descriptor.Private(info, unix.S_IFDIR, 0700, uint32(os.Geteuid())) {
		return os.ErrInvalid
	}
	err = operation(dir, stage)
	if _, ok := descriptor.Named(dir, name, stage); !ok {
		return os.ErrInvalid
	}
	// rmdir can only retire empty staging. Retained evidence makes the
	// operation uncertain even if the original error was a conflict.
	if cleanup := unix.Unlinkat(dir, name, unix.AT_REMOVEDIR); cleanup != nil {
		return cleanup
	}
	return err
}

func absent(dir int, name string) bool {
	var info unix.Stat_t
	return errors.Is(unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

func matches(dir int, name string, want repo.ConfigFile) bool {
	got, _, err := read(dir, name)
	return err == nil && got == want
}

func candidate(stage int, text string, mode os.FileMode) (repo.ConfigFile, error) {
	fd, err := unix.Openat(stage, "new", unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return repo.ConfigFile{}, err
	}
	file := os.NewFile(uintptr(fd), "new")
	if _, err = file.WriteString(text); err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	info, ok := descriptor.Named(stage, "new", fd)
	if closed := file.Close(); err == nil {
		err = closed
	}
	if !ok {
		return repo.ConfigFile{}, os.ErrInvalid
	}
	if err != nil {
		return repo.ConfigFile{}, errors.Join(err, unix.Unlinkat(stage, "new", 0))
	}
	return snapshot(info, text), nil
}

func (f *File) replace(name string, before repo.ConfigFile, text string, mode os.FileMode) error {
	return f.stage(func(dir, stage int) error {
		next, err := candidate(stage, text, mode)
		if err != nil {
			return err
		}
		if err := f.exchange(stage, "new", dir, name); err != nil {
			if !matches(stage, "new", next) {
				return os.ErrInvalid
			}
			return errors.Join(err, unix.Unlinkat(stage, "new", 0))
		}
		displaced, _, err := read(stage, "new")
		if err != nil || displaced.Version == "" {
			return os.ErrInvalid
		}
		if displaced == before {
			if !matches(dir, name, next) || !matches(stage, "new", before) {
				return os.ErrInvalid
			}
			return unix.Unlinkat(stage, "new", 0)
		}
		// Undo once, only while our candidate still occupies the public name.
		if !matches(stage, "new", displaced) || !matches(dir, name, next) {
			return os.ErrInvalid
		}
		if err := f.exchange(stage, "new", dir, name); err != nil {
			return err
		}
		if !matches(dir, name, displaced) || !matches(stage, "new", next) {
			return os.ErrInvalid
		}
		if err := unix.Unlinkat(stage, "new", 0); err != nil {
			return err
		}
		return config.ErrChanged
	})
}

// remove moves each name exclusively into staging. Restoration must never
// overwrite a new file published into the vacated name.
func (f *File) remove(name string, before, marker repo.ConfigFile) error {
	return f.stage(func(dir, stage int) error {
		if err := f.take(dir, stage, name, before); err != nil {
			return err
		}
		if marker.Version != "" {
			if err := f.take(dir, stage, name+created, marker); err != nil {
				if restore(dir, stage, name, before) != nil {
					return os.ErrInvalid
				}
				return err
			}
			if !absent(dir, name) || !absent(dir, name+created) ||
				!matches(stage, name, before) || !matches(stage, name+created, marker) {
				return os.ErrInvalid
			}
			if err := unix.Unlinkat(stage, name+created, 0); err != nil {
				return err
			}
		}
		if !absent(dir, name) || !matches(stage, name, before) {
			return os.ErrInvalid
		}
		return unix.Unlinkat(stage, name, 0)
	})
}

func (f *File) take(dir, stage int, name string, before repo.ConfigFile) error {
	if err := f.move(dir, name, stage, name); err != nil {
		return err
	}
	got, _, err := read(stage, name)
	if err != nil || got.Version == "" {
		return os.ErrInvalid
	}
	if got != before {
		if err := restore(dir, stage, name, got); err != nil {
			return err
		}
		return config.ErrChanged
	}
	return nil
}

func restore(dir, stage int, name string, saved repo.ConfigFile) error {
	if !matches(stage, name, saved) {
		return os.ErrInvalid
	}
	if err := descriptor.MoveNew(stage, name, dir, name); err != nil {
		return err
	}
	if !matches(dir, name, saved) {
		return os.ErrInvalid
	}
	return nil
}
