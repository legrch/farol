package config

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/id"
)

// Only verified objects may be discarded here. A failed verification leaves
// the private directory intact, outside the legacy temporary-file sweep.
func (f *Repo) stage(operation func(int, int) error) error {
	if err := f.verify(); err != nil {
		return err
	}
	uuid, err := (id.Random{}).New()
	if err != nil {
		return err
	}
	dir := int(f.dir.Fd())
	name := "." + filepath.Base(f.path) + "." + uuid + ".stage"
	if err := unix.Mkdirat(dir, name, 0700); err != nil {
		return err
	}
	stage, err := unix.Openat(dir, name, directoryFlags|unix.O_NOFOLLOW, 0)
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
	if err != nil {
		return err
	}
	// The change stands either way: a failure leaves its durability unknown.
	return f.persist()
}

func absent(dir int, name string) bool {
	var info unix.Stat_t
	return errors.Is(unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

func matches(dir int, name string, want repoport.ConfigFile) bool {
	got, _, err := read(dir, name)
	return err == nil && got == want
}

func candidate(stage int, text string, mode os.FileMode) (repoport.ConfigFile, error) {
	fd, err := unix.Openat(stage, "new", unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return repoport.ConfigFile{}, err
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
		return repoport.ConfigFile{}, os.ErrInvalid
	}
	if err != nil {
		return repoport.ConfigFile{}, errors.Join(err, unix.Unlinkat(stage, "new", 0))
	}
	return snapshot(info, text), nil
}

func (f *Repo) replace(name string, before repoport.ConfigFile, text string, mode os.FileMode) error {
	return f.stage(func(dir, stage int) error {
		next, err := candidate(stage, text, mode)
		if err != nil {
			return err
		}
		err = f.verify()
		if err == nil {
			err = f.exchange(stage, "new", dir, name)
		}
		if err != nil {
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
		return domain.ErrConfigChanged
	})
}

// remove moves each name exclusively into staging. Restoration must never
// overwrite a new file published into the vacated name.
func (f *Repo) remove(name string, before, marker repoport.ConfigFile) error {
	return f.stage(func(dir, stage int) error {
		if err := f.verify(); err != nil {
			return err
		}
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

func (f *Repo) take(dir, stage int, name string, before repoport.ConfigFile) error {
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
		return domain.ErrConfigChanged
	}
	return nil
}

func restore(dir, stage int, name string, saved repoport.ConfigFile) error {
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
