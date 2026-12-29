package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
)

func (f *File) Sweep() error {
	directory := filepath.Dir(f.path)
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var first error
	for _, suffix := range []string{"", backups[0], backups[1]} {
		prefix := "." + filepath.Base(f.path) + suffix + "."
		for _, entry := range entries {
			id, ok := strings.CutPrefix(entry.Name(), prefix)
			if !ok || !strings.HasSuffix(id, ".tmp") || !uuid.V4(strings.TrimSuffix(id, ".tmp")) {
				continue
			}
			path := filepath.Join(directory, entry.Name())
			if _, active := f.writing.Load(path); active {
				continue
			}
			err = sweep(path)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func sweep(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil
	}
	if age := time.Since(info.ModTime()); age >= 0 && age < time.Minute {
		return os.ErrExist
	}
	if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
