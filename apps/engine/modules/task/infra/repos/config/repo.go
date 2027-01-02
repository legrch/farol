// Package config owns the Codex file and the remnants of legacy writes.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

const created = ".farol-created"

// maxBytes bounds what one reading of the owner's file takes into memory.
const maxBytes = 4 << 20

var backups = []string{".farol-backup", ".farol-selection-backup"}

type Repo struct {
	path           string
	profile        *binding
	dir            *os.File
	missing        bool
	absentAtLaunch bool
	exchange       func(int, string, int, string) error
	move           func(int, string, int, string) error
	// sync waits for the disk to hold the names of a directory.
	sync func(*os.File) error
	// unsynced says that a change stands whose names the disk may not hold.
	unsynced bool
}

// persist waits for the disk to hold the names of the pinned directory.
func (f *Repo) persist() error {
	f.unsynced = true
	if err := f.sync(f.dir); err != nil {
		return err
	}
	f.unsynced = false
	return nil
}

func (f *Repo) ReadConfig() (repoport.ConfigFile, error) {
	if err := f.pin(); err != nil || f.missing {
		return repoport.ConfigFile{}, err
	}
	current, _, err := read(int(f.dir.Fd()), filepath.Base(f.path))
	if err == nil {
		err = f.verify()
	}
	return current, err
}

func read(dir int, name string) (repoport.ConfigFile, os.FileMode, error) {
	var empty repoport.ConfigFile
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return empty, 0, nil
	}
	if errors.Is(err, unix.ELOOP) {
		return empty, 0, domain.ErrConfigLink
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
	data, err := limit.Read(file, maxBytes)
	if errors.Is(err, limit.ErrTooLarge) {
		return empty, 0, os.ErrInvalid
	}
	if err != nil {
		return empty, 0, err
	}
	after, ok := descriptor.Named(dir, name, fd)
	if !ok || !descriptor.Stable(info, after) {
		return empty, 0, domain.ErrConfigChanged
	}
	return snapshot(info, string(data)), os.FileMode(info.Mode).Perm(), nil
}

func snapshot(info unix.Stat_t, text string) repoport.ConfigFile {
	// A rename changes ctime. Compare the displaced inode, contents and
	// metadata that survive a rename, including the original permissions.
	version := fmt.Sprintf("%d:%d:%d:%d:%d:%d:%d:%d", info.Dev, info.Ino, info.Size, info.Mtim.Nano(), info.Mode, info.Uid, info.Gid, info.Nlink)
	return repoport.ConfigFile{
		Text:    text,
		Version: version,
	}
}

func (f *Repo) SaveConfig(p repoport.SaveConfigParams) error {
	if f.dir == nil || p.Before.Version == "" {
		return domain.ErrConfigChanged
	}
	if err := f.verify(); err != nil {
		return err
	}
	dir, name := int(f.dir.Fd()), filepath.Base(f.path)
	now, mode, err := read(dir, name)
	if err != nil {
		return err
	}
	if now != p.Before {
		return domain.ErrConfigChanged
	}
	if p.Text == "" {
		marker, _, err := read(dir, name+created)
		if err != nil {
			return os.ErrInvalid
		}
		if marker.Version != "" {
			return f.remove(name, p.Before, marker)
		}
	}
	return f.replace(name, p.Before, p.Text, mode)
}

func (f *Repo) CleanBackups(clean func(string) (string, error)) error {
	if err := f.pin(); err != nil || f.missing {
		return err
	}
	var first error
	for _, suffix := range backups {
		name := filepath.Base(f.path) + suffix
		old, _, err := read(int(f.dir.Fd()), name)
		if errors.Is(err, domain.ErrConfigLink) {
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
	if first != nil {
		return first
	}
	return f.verify()
}
