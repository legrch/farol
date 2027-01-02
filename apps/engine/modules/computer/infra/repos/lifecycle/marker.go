package lifecycle

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/limit"
)

func (r *Repo) HasMarker(name string) (bool, error) {
	return r.present(name, standing(name))
}

func (r *Repo) HasRevocableMarker(name string) (bool, error) {
	return r.present(name, lifecycle.Revocable)
}

// standing judges what the marker of that name holds.
func standing(name string) func(string) bool {
	return func(content string) bool { return lifecycle.Stands(name, content) }
}

func (r *Repo) present(name string, stands func(string) bool) (there bool, err error) {
	err = r.in(0, func(dir int) error {
		there, err = r.judge(dir, name, stands)
		return err
	})
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return there && err == nil, err
}

// judge answers whether an entry is a private marker whose content stands. The
// stopping marker may also be the empty private directory an older maintenance
// made.
func (r *Repo) judge(dir int, name string, stands func(string) bool) (bool, error) {
	var info unix.Stat_t
	if err := unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return false, nil
		}
		return false, err
	}
	if name == lifecycle.Stopping && kind(info) == unix.S_IFDIR {
		target := filepath.Join(r.directory, name)
		if !descriptor.Owned(info) || !canonical(target) {
			return false, domain.ErrLifecycleMarker
		}
		entries, err := list(target)
		if err == nil && len(entries) != 0 {
			err = domain.ErrLifecycleMarker
		}
		return err == nil, err
	}
	if !descriptor.Plain(info) {
		return false, domain.ErrLifecycleMarker
	}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, err
	}
	file := os.NewFile(uintptr(fd), name)
	raw, err := limit.Read(file, int64(len(lifecycle.Content)))
	if closed := file.Close(); closed != nil {
		return false, closed
	}
	if errors.Is(err, limit.ErrTooLarge) || err == nil && !stands(string(raw)) {
		err = domain.ErrLifecycleMarker
	}
	return err == nil, err
}

// CreateMarker makes a marker that is not there yet. It is written under a name of its
// own, which no rule of the directory reads, and takes the marker's name only
// then, so that a reader beside the writer never finds half of it. What a failed
// write left takes the name only where it closes admission: a Stop or a
// revocation cut short stands as a whole one does. Any other is taken back.
func (r *Repo) CreateMarker(name string) (created bool, err error) {
	id, err := r.NewIdentity()
	if err != nil {
		return false, err
	}
	temporary := ".writing-" + id
	err = r.change(unix.O_NOFOLLOW, func(dir int) (bool, error) {
		if there, err := r.judge(dir, name, standing(name)); there || err != nil {
			return false, err
		}
		fd, err := unix.Openat(dir, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if err != nil {
			return false, err
		}
		written := r.write(fd, temporary)
		if written != nil && !lifecycle.Closes(name) {
			return false, errors.Join(written, unix.Unlinkat(dir, temporary, 0))
		}
		if err := descriptor.RenameNew(dir, temporary, name); err != nil {
			// Another writer may have taken the name in between.
			if errors.Is(err, unix.EEXIST) {
				var there bool
				if there, err = r.judge(dir, name, standing(name)); err == nil && !there {
					err = domain.ErrLifecycleMarker
				}
			}
			return false, errors.Join(err, unix.Unlinkat(dir, temporary, 0))
		}
		created = true
		// The name is made durable also over a content that was not.
		return true, errors.Join(written, r.sync(dir))
	})
	return created && err == nil, err
}

// write gives a new file the whole content of a marker, durably, and closes it.
func (r *Repo) write(fd int, name string) error {
	file := os.NewFile(uintptr(fd), name)
	return durable.Write(file, []byte(lifecycle.Content), func() error { return r.sync(fd) })
}

func (r *Repo) DeleteMarker(name string) error {
	return r.change(unix.O_NOFOLLOW, func(dir int) (bool, error) {
		err := unix.Unlinkat(dir, name, 0)
		return err == nil, err
	})
}

func (r *Repo) DeleteStoppingMarker() error {
	return r.change(unix.O_NOFOLLOW, func(dir int) (bool, error) {
		var info unix.Stat_t
		if err := unix.Fstatat(dir, lifecycle.Stopping, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return false, err
		}
		flags := 0
		if kind(info) == unix.S_IFDIR {
			flags = unix.AT_REMOVEDIR
		}
		err := unix.Unlinkat(dir, lifecycle.Stopping, flags)
		return err == nil, err
	})
}
