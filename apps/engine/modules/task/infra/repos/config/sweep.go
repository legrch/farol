package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/pkg/descriptor"
)

func (f *Repo) SweepConfig() error {
	if err := f.pin(); err != nil || f.missing {
		return err
	}
	// An earlier change whose sync failed is not done before one succeeds.
	if f.unsynced {
		if err := f.persist(); err != nil {
			return err
		}
	}
	home := filepath.Dir(f.path)
	fd, err := directory(int(f.dir.Fd()), ".")
	if err != nil {
		return err
	}
	list := os.NewFile(uintptr(fd), home)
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
			if !ok {
				continue
			}
			switch {
			case strings.HasSuffix(id, ".tmp") && uuid.V4(strings.TrimSuffix(id, ".tmp")):
				err = f.sweep(entry.Name())
			case strings.HasSuffix(id, ".stage") && uuid.V4(strings.TrimSuffix(id, ".stage")):
				err = f.retire(entry.Name())
			default:
				continue
			}
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (f *Repo) sweep(name string) error {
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
	return f.remove(name, old, repoport.ConfigFile{})
}

// Never unlink a staged file. The kernel will only retire an empty directory.
func (f *Repo) retire(name string) error {
	dir := int(f.dir.Fd())
	fd, err := directory(dir, name)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	info, ok := descriptor.Named(dir, name, fd)
	if !ok || !descriptor.Private(info, unix.S_IFDIR, 0700, uint32(os.Geteuid())) {
		return os.ErrInvalid
	}
	if err := f.verify(); err != nil {
		return err
	}
	return unix.Unlinkat(dir, name, unix.AT_REMOVEDIR)
}
