package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"golang.org/x/sys/unix"
)

func (f *File) Sweep() error {
	if err := f.pin(); err != nil || f.missing {
		return err
	}
	directory := filepath.Dir(f.path)
	fd, err := unix.Openat(int(f.dir.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	list := os.NewFile(uintptr(fd), directory)
	defer list.Close()
	entries, err := list.ReadDir(-1)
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
			err = f.sweep(entry.Name())
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (f *File) sweep(name string) error {
	dir := int(f.dir.Fd())
	var info unix.Stat_t
	err := unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFREG || int(info.Uid) != os.Geteuid() {
		return nil
	}
	if age := time.Since(time.Unix(0, info.Mtim.Nano())); age >= 0 && age < time.Minute {
		return os.ErrExist
	}
	old, _, err := read(dir, name)
	if err != nil || old.Version == "" {
		return err
	}
	if old != snapshot(info, old.Text) {
		return os.ErrInvalid
	}
	return f.remove(name, old, repo.ConfigFile{})
}
