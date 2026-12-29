// Package config owns the Codex file and the remnants of legacy writes.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
)

const created = ".farol-created"

var backups = []string{".farol-backup", ".farol-selection-backup"}

type File struct {
	path    string
	writing sync.Map
}

func Open(path string) *File { return &File{path: path} }

func (f *File) Read() (repo.ConfigFile, error) {
	if f.path == "" {
		return repo.ConfigFile{}, os.ErrInvalid
	}
	current, _, err := read(f.path)
	return current, err
}

func read(path string) (repo.ConfigFile, os.FileMode, error) {
	var empty repo.ConfigFile
	entry, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, 0, nil
	}
	if err != nil {
		return empty, 0, err
	}
	if entry.Mode()&os.ModeSymlink != 0 {
		return empty, 0, config.ErrLink
	}
	if !entry.Mode().IsRegular() {
		return empty, 0, os.ErrInvalid
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return empty, 0, config.ErrLink
	}
	if err != nil {
		return empty, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(info, entry) || !info.Mode().IsRegular() {
		return empty, 0, config.ErrChanged
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return empty, 0, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	version := fmt.Sprintf("%d:%d:%d:%d:%d", stat.Dev, stat.Ino, info.Size(), info.ModTime().UnixNano(), info.Mode())
	return repo.ConfigFile{Text: string(data), Version: version}, info.Mode().Perm(), nil
}

func unchanged(path string, before repo.ConfigFile) error {
	now, _, err := read(path)
	if err != nil {
		return err
	}
	if now != before {
		return config.ErrChanged
	}
	return nil
}

func (f *File) Save(before repo.ConfigFile, text string) error {
	marker := f.path + created
	if text == "" {
		info, err := os.Lstat(marker)
		if err == nil {
			if !info.Mode().IsRegular() {
				return os.ErrInvalid
			}
			if err = unchanged(f.path, before); err != nil {
				return err
			}
			if err = os.Remove(f.path); err != nil {
				return err
			}
			return os.Remove(marker)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	now, mode, err := read(f.path)
	if err != nil {
		return err
	}
	if now != before {
		return config.ErrChanged
	}
	return f.replace(f.path, before, text, mode)
}

func (f *File) replace(path string, before repo.ConfigFile, text string, mode os.FileMode) error {
	uuid, err := (id.Random{}).New()
	if err != nil {
		return err
	}
	name := "." + filepath.Base(path) + "." + uuid + ".tmp"
	tmp := filepath.Join(filepath.Dir(path), name)
	f.writing.Store(tmp, struct{}{})
	defer f.writing.Delete(tmp)
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err = file.WriteString(text); err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	closed := file.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	if err = unchanged(path, before); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (f *File) Backups(clean func(string) string) error {
	var first error
	for _, suffix := range backups {
		path := f.path + suffix
		old, _, err := read(path)
		if errors.Is(err, config.ErrLink) {
			continue
		}
		if err == nil && old.Version != "" {
			if text := clean(old.Text); text != old.Text {
				err = f.replace(path, old, text, 0600)
			}
		}
		if first == nil {
			first = err
		}
	}
	return first
}
