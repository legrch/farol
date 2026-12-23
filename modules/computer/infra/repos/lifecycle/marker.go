package lifecycle

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/limit"
)

func (r *Repo) Marker(name string) (there bool, err error) {
	err = r.in(0, func(dir int) error {
		there, err = r.judge(dir, name)
		return err
	})
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return there && err == nil, err
}

// judge answers whether an entry is a whole private marker. The stopping marker
// may also be the empty private directory an older maintenance made.
func (r *Repo) judge(dir int, name string) (bool, error) {
	var info unix.Stat_t
	if err := unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return false, nil
		}
		return false, err
	}
	if name == domain.Stopping && kind(info) == unix.S_IFDIR {
		target := filepath.Join(r.directory, name)
		if !owned(info) || !canonical(target) {
			return false, domain.ErrMarker
		}
		entries, err := list(target)
		if err == nil && len(entries) != 0 {
			err = domain.ErrMarker
		}
		return err == nil, err
	}
	if kind(info) != unix.S_IFREG || info.Nlink != 1 || !owned(info) {
		return false, domain.ErrMarker
	}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, err
	}
	file := os.NewFile(uintptr(fd), name)
	raw, err := limit.Read(file, int64(len(domain.Content)))
	if closed := file.Close(); closed != nil {
		return false, closed
	}
	if errors.Is(err, limit.ErrTooLarge) || err == nil && string(raw) != domain.Content {
		err = domain.ErrMarker
	}
	return err == nil, err
}

func (r *Repo) Mark(name string) (created bool, err error) {
	err = r.change(unix.O_NOFOLLOW, func(dir int) (bool, error) {
		fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if errors.Is(err, unix.EEXIST) {
			there, err := r.judge(dir, name)
			if err == nil && !there {
				err = domain.ErrMarker
			}
			return false, err
		}
		if err != nil {
			return false, err
		}
		created = true
		file := os.NewFile(uintptr(fd), name)
		n, err := file.WriteString(domain.Content)
		if err == nil && n != len(domain.Content) {
			err = io.ErrShortWrite
		}
		if err == nil {
			err = r.sync(fd)
		}
		if err = errors.Join(err, file.Close()); err == nil {
			err = r.sync(dir)
		}
		return true, err
	})
	return created && err == nil, err
}

func (r *Repo) Unmark(name string) error {
	return r.change(unix.O_NOFOLLOW, func(dir int) (bool, error) {
		err := unix.Unlinkat(dir, name, 0)
		return err == nil, err
	})
}

func (r *Repo) Resume() error {
	return r.change(unix.O_NOFOLLOW, func(dir int) (bool, error) {
		var info unix.Stat_t
		if err := unix.Fstatat(dir, domain.Stopping, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return false, err
		}
		flags := 0
		if kind(info) == unix.S_IFDIR {
			flags = unix.AT_REMOVEDIR
		}
		err := unix.Unlinkat(dir, domain.Stopping, flags)
		return err == nil, err
	})
}
