//go:build darwin

package mutation

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// errRetainAbort ends one pass without touching the store; the next pass or
// start retries it. It carries no path.
var errRetainAbort = errors.New("retention: pass aborted before the swap")

// errNoClone means this volume cannot clone or swap; only the unlink path runs.
var errNoClone = errors.New("retention: the volume does not clone")

// sameFile is the identity a record keeps while nobody writes it.
func sameFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mtim == b.Mtim && a.Mode == b.Mode && a.Nlink == b.Nlink && a.Uid == b.Uid
}

const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

func openDirAt(parent int, name string) (int, error) {
	return unix.Openat(parent, name, dirFlags, 0)
}

// openPrivateDir opens a child directory and requires it to be a private
// directory of this user on the expected device.
func openPrivateDir(parent int, name string, uid uint32, device int32) (int, error) {
	fd, err := openDirAt(parent, name)
	if err != nil {
		return -1, err
	}
	s, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(s, unix.S_IFDIR, 0700, uid) || s.Dev != device {
		_ = unix.Close(fd)
		return -1, unix.EPERM
	}
	return fd, nil
}

// ensureDir opens name under parent as a private directory, creating it first
// when it does not exist.
func ensureDir(parent int, name string, uid uint32, device int32) (int, error) {
	if err := unix.Mkdirat(parent, name, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, err
	}
	return openPrivateDir(parent, name, uid, device)
}

// fullSync flushes the volume's cache for fd. A filesystem without
// F_FULLFSYNC falls back to fsync, the strongest flush it has.
func fullSync(fd int) error {
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_FULLFSYNC, 0); err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.EINVAL) {
			return unix.Fsync(fd)
		}
		return err
	}
	return nil
}

func listNames(fd int) ([]string, error) {
	again, err := unix.Openat(fd, ".", dirFlags, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(again), "retention-listing")
	names, readErr := f.Readdirnames(-1)
	closeErr := f.Close()
	if readErr != nil && readErr != io.EOF {
		return nil, readErr
	}
	return names, closeErr
}

// readFileAt reads a private regular file of this user, at most max bytes.
func readFileAt(dir int, name string, uid uint32, max int64) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	s, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(s, unix.S_IFREG, 0600, uid) || s.Size > max {
		return nil, unix.EPERM
	}
	return limit.Read(f, max)
}

// writeFileAt publishes name atomically: a temp file, fsync, rename, then an
// fsync of the directory. A reader sees the whole file or the previous one.
func writeFileAt(dir int, name string, data []byte) error {
	temp, err := descriptor.Name("."+name+".tmp-", 8, "")
	if err != nil {
		return err
	}
	fd, err := unix.Openat(dir, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), temp)
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		_ = unix.Unlinkat(dir, temp, 0)
		return err
	}
	if err := unix.Renameat(dir, temp, dir, name); err != nil {
		_ = unix.Unlinkat(dir, temp, 0)
		return err
	}
	return unix.Fsync(dir)
}

// cloneFile copies one record into dst by copy-on-write clone, keeps its
// mtime and checks the result: a regular private file of this user with one
// link, the source's size and its exact mtime. No flush here; the pass flushes
// once for all of them.
func cloneFile(src int, name string, dst int, want unix.Stat_t, uid uint32) error {
	if err := unix.Clonefileat(src, name, dst, name, unix.CLONE_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EXDEV) {
			return errNoClone
		}
		return err
	}
	if err := unix.UtimesNanoAt(dst, name, []unix.Timespec{want.Atim, want.Mtim}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	fd, err := unix.Openat(dst, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	got, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(got, unix.S_IFREG, 0600, uid) || got.Size != want.Size || got.Mtim != want.Mtim {
		return unix.EIO
	}
	return nil
}

// removeTree unlinks every file of the directory name under parent, child
// first, then the directory itself. It stops with the context's error between
// batches and leaves what remains for the caller's recovery.
func removeTree(ctx context.Context, parent int, name string, depth int) error {
	fd, err := openDirAt(parent, name)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	names, err := listNames(fd)
	if err != nil {
		_ = unix.Close(fd)
		return err
	}
	for n, child := range names {
		if n%256 == 255 && ctx.Err() != nil {
			_ = unix.Close(fd)
			return ctx.Err()
		}
		var s unix.Stat_t
		if err := unix.Fstatat(fd, child, &s, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if errors.Is(err, unix.ENOENT) {
				continue
			}
			_ = unix.Close(fd)
			return err
		}
		if uint32(s.Mode)&unix.S_IFMT == unix.S_IFDIR {
			if depth <= 0 {
				_ = unix.Close(fd)
				return unix.ENOTEMPTY
			}
			if err := removeTree(ctx, fd, child, depth-1); err != nil {
				_ = unix.Close(fd)
				return err
			}
			continue
		}
		if err := unix.Unlinkat(fd, child, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			_ = unix.Close(fd)
			return err
		}
	}
	if err := unix.Close(fd); err != nil {
		return err
	}
	if err := unix.Unlinkat(parent, name, unix.AT_REMOVEDIR); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

// fileAge reports a directory entry's mtime, for the quarantine slot.
func entryMTime(dir int, name string) (time.Time, error) {
	var s unix.Stat_t
	if err := unix.Fstatat(dir, name, &s, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return time.Time{}, err
	}
	return time.Unix(s.Mtim.Unix()), nil
}
