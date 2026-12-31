//go:build darwin || linux

package codex

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/task/domain"

	"golang.org/x/sys/unix"
)

const gitMetadataMaxBytes = 4096

const gitMetadataMaxDescriptors = 1024

// gitMetadataStamp excludes access time: reading a file can change it. Change
// time, modification time, ownership, link count and identity remain binding.
type gitMetadataStamp struct {
	device, inode, links uint64
	size                 int64
	mode, uid, gid       uint32
	modified, changed    unix.Timespec
}

func gitMetadataIdentity(s unix.Stat_t) gitMetadataStamp {
	return gitMetadataStamp{uint64(s.Dev), uint64(s.Ino), uint64(s.Nlink), s.Size, uint32(s.Mode), s.Uid, s.Gid, s.Mtim, s.Ctim}
}

type gitMetadataHeld struct {
	file      *os.File
	parent    *gitMetadataHeld
	name      string
	stamp     gitMetadataStamp
	data      []byte // nil for directories; metadata files are always nonempty
	directory bool
}

func (h *gitMetadataHeld) matches(s unix.Stat_t) bool {
	got := gitMetadataIdentity(s)
	if h.directory {
		// Unrelated entries can change ancestor directory times and link counts.
		// Their selected names, physical identities, modes and owners stay fixed.
		return got.device == h.stamp.device && got.inode == h.stamp.inode && got.mode == h.stamp.mode && got.uid == h.stamp.uid && got.gid == h.stamp.gid
	}
	return got == h.stamp
}

type gitMetadataAbsent struct {
	parent *gitMetadataHeld
	name   string
}

// One read owns every descriptor until the final identity/content recheck.
// There is no process, Git configuration, environment lookup or repository
// discovery. Only explicitly selected normal and linked worktrees are supported.
type gitMetadataReader struct {
	ctx    context.Context
	dirs   map[string]*gitMetadataHeld
	held   []*gitMetadataHeld
	absent []gitMetadataAbsent
	closed bool
	// gitDirectory is where resolve found the worktree's own HEAD.
	gitDirectory string
}

func newGitMetadataReader(ctx context.Context) *gitMetadataReader {
	return &gitMetadataReader{ctx: ctx, dirs: make(map[string]*gitMetadataHeld)}
}

func (r *gitMetadataReader) check() error {
	if r == nil || r.ctx == nil || r.closed {
		return domain.ErrIdentity
	}
	return r.ctx.Err()
}

func (r *gitMetadataReader) close() {
	for n := len(r.held) - 1; n >= 0; n-- {
		_ = r.held[n].file.Close()
	}
	r.closed = true
}

// hold keeps one descriptor; limit is the most a file may hold.
func (r *gitMetadataReader) hold(fd int, parent *gitMetadataHeld, name string, directory bool, limit int64) (*gitMetadataHeld, error) {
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
	h := &gitMetadataHeld{file: f, parent: parent, name: name, stamp: gitMetadataIdentity(s), directory: directory}
	r.held = append(r.held, h)
	return h, nil
}

func (r *gitMetadataReader) directory(path string) (*gitMetadataHeld, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	if path != "/" && !canonical(path) {
		return nil, domain.ErrIdentity
	}
	if held := r.dirs[path]; held != nil {
		return held, nil
	}
	if len(r.held) >= gitMetadataMaxDescriptors {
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
	if len(r.held) >= gitMetadataMaxDescriptors {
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

func (r *gitMetadataReader) read(path string) ([]byte, error) {
	return r.upTo(path, gitMetadataMaxBytes)
}

func (r *gitMetadataReader) upTo(path string, limit int64) ([]byte, error) {
	parent, err := r.directory(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	if !canonical(path) || len(r.held) >= gitMetadataMaxDescriptors {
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

func (r *gitMetadataReader) bytes(h *gitMetadataHeld) ([]byte, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	var before, after unix.Stat_t
	if unix.Fstat(int(h.file.Fd()), &before) != nil || gitMetadataIdentity(before) != h.stamp {
		return nil, domain.ErrIdentity
	}
	data := make([]byte, int(h.stamp.size)+1)
	n, err := h.file.ReadAt(data, 0)
	if n != int(h.stamp.size) || err != io.EOF || unix.Fstat(int(h.file.Fd()), &after) != nil || gitMetadataIdentity(after) != h.stamp {
		return nil, domain.ErrIdentity
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	return data[:n], nil
}

func (r *gitMetadataReader) unchanged(held *gitMetadataHeld) error {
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

func (r *gitMetadataReader) verify() error {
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
