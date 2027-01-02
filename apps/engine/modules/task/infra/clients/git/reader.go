//go:build darwin || linux

package git

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"

	"golang.org/x/sys/unix"
)

const maxBytes = 4096

const maxDescriptors = 1024

type held struct {
	file      *os.File
	parent    *held
	name      string
	stamp     filesystemclient.Stamp
	data      []byte // nil for directories; metadata files are always nonempty
	directory bool
}

func (h *held) matches(s unix.Stat_t) bool {
	got := filesystemclient.Identity(s)
	if h.directory {
		// Unrelated entries can change ancestor directory times and link counts.
		// Their selected names, physical identities, modes and owners stay fixed.
		return got.Device == h.stamp.Device && got.Inode == h.stamp.Inode && got.Mode == h.stamp.Mode && got.UID == h.stamp.UID && got.GID == h.stamp.GID
	}
	return got == h.stamp
}

type absent struct {
	parent *held
	name   string
}

// One read owns every descriptor until the final identity/content recheck.
// There is no process, Git configuration, environment lookup or repository
// discovery. Only explicitly selected normal and linked worktrees are supported.
type reader struct {
	ctx    context.Context
	dirs   map[string]*held
	held   []*held
	absent []absent
	closed bool
	// directoryPath is where resolve found the worktree's own HEAD.
	directoryPath string
}

func newReader(ctx context.Context) *reader {
	return &reader{
		ctx:  ctx,
		dirs: make(map[string]*held),
	}
}

func (r *reader) check() error {
	if r == nil || r.ctx == nil || r.closed {
		return domain.ErrIdentity
	}
	return r.ctx.Err()
}

func (r *reader) close() {
	for n := len(r.held) - 1; n >= 0; n-- {
		_ = r.held[n].file.Close()
	}
	r.closed = true
}

// hold keeps one descriptor; limit is the most a file may hold.
func (r *reader) hold(fd int, parent *held, name string, directory bool, limit int64) (*held, error) {
	f := os.NewFile(uintptr(fd), name)
	if f == nil {
		_ = unix.Close(fd)
		return nil, domain.ErrIdentity
	}
	var s unix.Stat_t
	if unix.Fstat(fd, &s) != nil || (directory && s.Mode&unix.S_IFMT != unix.S_IFDIR) ||
		(!directory && (s.Mode&unix.S_IFMT != unix.S_IFREG || s.Nlink != 1 || s.Size <= 0 || s.Size > limit)) {
		_ = f.Close()
		return nil, domain.ErrIdentity
	}
	h := &held{
		file:      f,
		parent:    parent,
		name:      name,
		stamp:     filesystemclient.Identity(s),
		directory: directory,
	}
	r.held = append(r.held, h)
	return h, nil
}

func (r *reader) directory(path string) (*held, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	if path != "/" && !filesystemclient.Canonical(path) {
		return nil, domain.ErrIdentity
	}
	if held := r.dirs[path]; held != nil {
		return held, nil
	}
	if len(r.held) >= maxDescriptors {
		return nil, domain.ErrIdentity
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if path == "/" {
		fd, err := unix.Open("/", flags, 0)
		if err != nil {
			return nil, domain.ErrIdentity
		}
		h, err := r.hold(fd, nil, "/", true, 0)
		if err == nil {
			r.dirs[path] = h
		}
		return h, err
	}
	parent, err := r.directory(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if len(r.held) >= maxDescriptors {
		return nil, domain.ErrIdentity
	}
	fd, err := unix.Openat(int(parent.file.Fd()), filepath.Base(path), flags, 0)
	if err != nil {
		return nil, domain.ErrIdentity
	}
	h, err := r.hold(fd, parent, filepath.Base(path), true, 0)
	if err == nil {
		r.dirs[path] = h
	}
	return h, err
}

func (r *reader) read(path string) ([]byte, error) {
	return r.upTo(path, maxBytes)
}

func (r *reader) upTo(path string, limit int64) ([]byte, error) {
	parent, err := r.directory(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	if !filesystemclient.Canonical(path) || len(r.held) >= maxDescriptors {
		return nil, domain.ErrIdentity
	}
	fd, err := unix.Openat(int(parent.file.Fd()), filepath.Base(path), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, domain.ErrIdentity
	}
	h, err := r.hold(fd, parent, filepath.Base(path), false, limit)
	if err != nil {
		return nil, err
	}
	data, err := r.bytes(h)
	if err != nil {
		return nil, err
	}
	h.data = data
	return data, nil
}

func (r *reader) bytes(h *held) ([]byte, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	var before, after unix.Stat_t
	if unix.Fstat(int(h.file.Fd()), &before) != nil || filesystemclient.Identity(before) != h.stamp {
		return nil, domain.ErrIdentity
	}
	data := make([]byte, int(h.stamp.Size)+1)
	n, err := h.file.ReadAt(data, 0)
	if n != int(h.stamp.Size) || err != io.EOF || unix.Fstat(int(h.file.Fd()), &after) != nil || filesystemclient.Identity(after) != h.stamp {
		return nil, domain.ErrIdentity
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	return data[:n], nil
}

func (r *reader) unchanged(held *held) error {
	if err := r.check(); err != nil {
		return err
	}
	var opened, named unix.Stat_t
	if unix.Fstat(int(held.file.Fd()), &opened) != nil || !held.matches(opened) {
		return domain.ErrIdentity
	}
	if held.parent != nil && (unix.Fstatat(int(held.parent.file.Fd()), held.name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !held.matches(named)) {
		return domain.ErrIdentity
	}
	return nil
}

func (r *reader) verify() error {
	if err := r.check(); err != nil {
		return err
	}
	for _, held := range r.held {
		if err := r.unchanged(held); err != nil {
			return err
		}
		if held.data != nil {
			current, err := r.bytes(held)
			if err != nil {
				return err
			}
			if !bytes.Equal(current, held.data) {
				return domain.ErrIdentity
			}
		}
	}
	for _, absent := range r.absent {
		if err := r.check(); err != nil {
			return err
		}
		var s unix.Stat_t
		if err := unix.Fstatat(int(absent.parent.file.Fd()), absent.name, &s, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
			return domain.ErrIdentity
		}
	}
	// Recheck the held directory names after the metadata reads, from leaves
	// back to /. Descriptor reads alone cannot detect a renamed ancestor.
	for n := len(r.held) - 1; n >= 0; n-- {
		if r.held[n].directory {
			if err := r.unchanged(r.held[n]); err != nil {
				return err
			}
		}
	}
	return r.check()
}
