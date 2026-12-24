//go:build darwin || linux

package recovery

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Parent opens the selected root, the parent of the Chat being preserved, and
// requires its pinned identity, the effective user as owner and private mode.
// The caller owns and closes the returned descriptor.
func Parent(in profile.Binding) (fd int, err error) {
	fd, err = unix.Open(in.Root, profile.OpenFlags, 0)
	if err != nil {
		return -1, handoff.Refused
	}
	var s unix.Stat_t
	if unix.Fstat(fd, &s) != nil || uint64(s.Dev) != in.Device || s.Ino != in.Inode || s.Uid != uint32(os.Geteuid()) || uint32(s.Mode)&07777 != 0700 {
		unix.Close(fd)
		return -1, handoff.Refused
	}
	return fd, nil
}

// Verify requalifies the profile and requires the exact preserved evidence:
// the same Computer and Task roots, the fresh Chat, the archived inventory and
// the pending intent. Any difference is handoff.Unknown.
func Verify(ctx context.Context, binding profile.Binding, computer, task profile.Root, p *Preservation) (resultErr error) {
	if p == nil || ctx == nil || ctx.Err() != nil {
		return handoff.Refused
	}
	q, err := profile.Qualify(binding)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, q.Close()) }()
	c, ch, err := q.Roots()
	t, te := q.TaskRoot()
	if err != nil || te != nil || c != computer || ch != p.NewChat || t != task {
		return handoff.Unknown
	}
	files, err := ArchiveFiles(ctx, p.Archive)
	if err != nil || !reflect.DeepEqual(files, p.Files) {
		return handoff.Unknown
	}
	intent, err := PendingFile(binding.Root)
	if err != nil || intent != p.PendingIdentity || intent.SHA256 != p.PendingDigest {
		return handoff.Unknown
	}
	return nil
}

// PendingFile reads the exact identity and digest of root's pending intent: a
// private, owned, singly linked, bounded regular file that does not change
// while it is read.
func PendingFile(root string) (value File, resultErr error) {
	file := PendingPath(root)
	fd, err := unix.Open(file, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return value, handoff.Refused
	}
	f := os.NewFile(uintptr(fd), "empty-recovery-intent")
	defer func() {
		if f.Close() != nil {
			resultErr = handoff.Unknown
		}
	}()
	var a, b, n unix.Stat_t
	if unix.Fstat(fd, &a) != nil || uint32(a.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(a.Mode)&07777 != 0600 || a.Uid != uint32(os.Geteuid()) || a.Nlink != 1 || a.Size < 2 || a.Size > 65536 {
		return value, handoff.Refused
	}
	raw, err := limit.Read(f, 65536)
	if err != nil || len(raw) != int(a.Size) || unix.Fstat(fd, &b) != nil || unix.Lstat(file, &n) != nil || !SameStat(a, b) || !SameStat(b, n) {
		return value, handoff.Refused
	}
	return File{Device: uint64(b.Dev), Inode: b.Ino, Mode: uint32(b.Mode), OwnerUID: b.Uid, SHA256: sha256.Sum256(raw)}, nil
}

// ArchiveFiles is the exact bounded inode and content inventory of the already
// qualified empty Chat at root. It is preserved evidence, not a generic profile
// copier or authority reader.
func ArchiveFiles(ctx context.Context, root profile.Root) (result map[string]File, resultErr error) {
	result = make(map[string]File)
	total := 0
	var walk func(string, string, *profile.Root) error
	walk = func(directory, relative string, selected *profile.Root) (resultErr error) {
		fd, err := unix.Open(directory, profile.OpenFlags, 0)
		if err != nil {
			return handoff.Refused
		}
		f := os.NewFile(uintptr(fd), "empty-chat-inventory")
		defer func() {
			if f.Close() != nil {
				resultErr = handoff.Unknown
			}
		}()
		var before, after, named unix.Stat_t
		if unix.Fstat(fd, &before) != nil || before.Uid != root.OwnerUID || uint32(before.Mode)&07777 != 0700 || unix.Lstat(directory, &named) != nil || named.Dev != before.Dev || named.Ino != before.Ino || selected != nil && (uint64(before.Dev) != selected.Device || before.Ino != selected.Inode) {
			return handoff.Refused
		}
		names, err := f.Readdirnames(2053)
		if err != nil && err != io.EOF || len(names) > 2052 {
			return handoff.Refused
		}
		if more, err := f.Readdirnames(1); len(more) != 0 || err != io.EOF {
			return handoff.Refused
		}
		for _, name := range names {
			if ctx.Err() != nil || len(result) >= 2052 {
				return handoff.Refused
			}
			var s unix.Stat_t
			if unix.Fstatat(fd, name, &s, unix.AT_SYMLINK_NOFOLLOW) != nil || s.Uid != root.OwnerUID {
				return handoff.Refused
			}
			key := filepath.Join(relative, name)
			if uint32(s.Mode)&unix.S_IFMT == unix.S_IFDIR {
				if relative != "" || name != "chat-results" || uint32(s.Mode)&07777 != 0700 {
					return handoff.Refused
				}
				result[key] = File{Device: uint64(s.Dev), Inode: s.Ino, Mode: uint32(s.Mode), OwnerUID: s.Uid}
				if err := walk(filepath.Join(directory, name), key, &profile.Root{Device: uint64(s.Dev), Inode: s.Ino}); err != nil {
					return err
				}
				continue
			}
			if uint32(s.Mode)&unix.S_IFMT != unix.S_IFREG || uint32(s.Mode)&07777 != 0600 || s.Nlink != 1 || s.Size < 0 || s.Size > 1048576 || total+int(s.Size) > 4194304 {
				return handoff.Refused
			}
			child, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
			if err != nil {
				return handoff.Refused
			}
			cf := os.NewFile(uintptr(child), "empty-chat-record")
			var a, b, n unix.Stat_t
			firstErr := unix.Fstat(child, &a)
			raw, readErr := limit.Read(cf, 1048576)
			lastErr := unix.Fstat(child, &b)
			nameErr := unix.Fstatat(fd, name, &n, unix.AT_SYMLINK_NOFOLLOW)
			closeErr := cf.Close()
			if firstErr != nil || readErr != nil || lastErr != nil || nameErr != nil || closeErr != nil || !SameStat(a, s) || !SameStat(a, b) || !SameStat(b, n) || len(raw) != int(s.Size) {
				return handoff.Refused
			}
			total += len(raw)
			result[key] = File{Device: uint64(s.Dev), Inode: s.Ino, Mode: uint32(s.Mode), OwnerUID: s.Uid, SHA256: sha256.Sum256(raw)}
		}
		if unix.Fstat(fd, &after) != nil || !SameStat(before, after) || unix.Lstat(directory, &named) != nil || !SameStat(named, after) {
			return handoff.Refused
		}
		return nil
	}
	if err := walk(root.Path, "", &root); err != nil {
		return nil, err
	}
	return result, nil
}

// SameStat compares the stable identity of two stats. Read access may update
// atime. Identity, ownership, links, bytes and mutation timestamps must stay
// exact; reading itself cannot constitute a write fence.
func SameStat(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// RefusePending refuses a profile whose pending intent exists or cannot be
// proven absent: a prepared recovery must complete before the profile runs.
func RefusePending(binding profile.Binding) (resultErr error) {
	fd, err := Parent(binding)
	if err != nil {
		return err
	}
	defer func() {
		if unix.Close(fd) != nil {
			resultErr = handoff.Unknown
		}
	}()
	var s unix.Stat_t
	if !errors.Is(unix.Lstat(PendingPath(binding.Root), &s), unix.ENOENT) {
		return handoff.Refused
	}
	return nil
}
