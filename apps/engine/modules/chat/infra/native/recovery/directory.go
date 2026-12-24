//go:build darwin || linux

package recovery

import (
	"context"
	"errors"
	"io"
	"os"
	"sort"

	recoverydomain "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// WithTask holds the Task directory across visit: it pins the directory's
// identity, requires the exact empty inventory before and after visit, and
// refuses any change to the retained directory baseline in between. The
// visitor's error and the final inventory's are joined.
func WithTask(ctx context.Context, root profile.Root, visit func() error) (resultErr error) {
	return withTaskInventory(ctx, root, visit, func() error { return Directory(ctx, root, map[string]uint32{}) })
}

// The inventory is a parameter only so tests can place changes at either scan
// boundary; WithTask always passes the real exact-directory inventory.
func withTaskInventory(ctx context.Context, root profile.Root, visit func() error, inventory func() error) (resultErr error) {
	if ctx == nil || ctx.Err() != nil || visit == nil {
		return profile.Fail(profile.Refused)
	}
	fd, err := unix.Open(root.Path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return profile.Fail(profile.Refused)
	}
	defer func() {
		if unix.Close(fd) != nil {
			resultErr = profile.Fail(profile.CleanupUnknown)
		}
	}()
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || uint64(before.Dev) != root.Device || uint64(before.Ino) != root.Inode {
		return profile.Fail(profile.Refused)
	}
	if inventory == nil {
		return profile.Fail(profile.Refused)
	}
	if err := inventory(); err != nil {
		return err
	}
	callbackErr := visit()
	// Span both complete scans with the SAME retained directory baseline.
	// Membership cannot be created/removed in a gap and become invisible merely
	// because the final inventory captured a fresh local timestamp baseline.
	finalInventoryErr := inventory()
	if ctx.Err() != nil || unix.Fstat(fd, &after) != nil || before.Dev != after.Dev || before.Ino != after.Ino || before.Mode != after.Mode || before.Uid != after.Uid || before.Mtim != after.Mtim || before.Ctim != after.Ctim || unix.Lstat(root.Path, &named) != nil || named.Dev != after.Dev || named.Ino != after.Ino {
		return profile.Fail(profile.Refused)
	}
	return errors.Join(callbackErr, finalInventoryErr)
}

// Namespaces requires the exact top-level inventory of all three roots: an
// empty Task, the Computer root's, and the Chat claims, journal, results
// directory and steps handoff attempt/commit pairs. The Computer root holds its
// fixed names and may hold, by name, what ComputerExtra admits: the journals and
// witnesses of its Access Store, in pairs that store can open, and the private
// files of its writes. None of those is read. It closes the lifecycle
// inspector's deliberately narrower snapshot scope: no unknown file, unrelated
// result or task is excused because a snapshot looks empty.
func Namespaces(ctx context.Context, computer, chat, task profile.Root, steps int) error {
	if ctx == nil || ctx.Err() != nil || steps < 1 || steps > 1024 {
		return profile.Fail(profile.Refused)
	}
	if err := Directory(ctx, task, map[string]uint32{}); err != nil {
		return err
	}
	if err := computerDirectory(ctx, computer); err != nil {
		return err
	}
	return Directory(ctx, chat, kinds(recoverydomain.ChatNames(steps)))
}

// kinds spells the admitted namespace kinds as the file types Directory
// requires.
func kinds(names map[string]recoverydomain.Kind) map[string]uint32 {
	types := make(map[string]uint32, len(names))
	for name, kind := range names {
		types[name] = unix.S_IFREG
		if kind == recoverydomain.Directory {
			types[name] = unix.S_IFDIR
		}
	}
	return types
}

// extras bounds what a root may hold beside its expected entries: the fixed
// optional names and what the killed writes of one lifetime left.
const extras = 64

// computerDirectory requires a closed Computer root's inventory: its fixed
// names, and only the files Computer's writers add to them, as its store can
// open them.
func computerDirectory(ctx context.Context, root profile.Root) error {
	return inventory(ctx, root, kinds(recoverydomain.ComputerNames()), recoverydomain.ComputerExtra, recoverydomain.ComputerPaired)
}

// Directory requires root to be the exact private directory it names, holding
// exactly the expected entries, each of its expected kind (unix.S_IFREG or
// unix.S_IFDIR): private, owned, singly linked files and private directories,
// with every claim and lock file empty. The directory must not change while it
// is read.
func Directory(ctx context.Context, root profile.Root, expected map[string]uint32) error {
	return inventory(ctx, root, expected, nil, nil)
}

// inventory is Directory over a root that may also hold the files optional
// admits, each judged like an expected one. whole, where given, judges the names
// together.
func inventory(ctx context.Context, root profile.Root, expected map[string]uint32, optional func(string) bool, whole func([]string) bool) (resultErr error) {
	if ctx == nil || ctx.Err() != nil || len(expected) > 2052 {
		return profile.Fail(profile.Refused)
	}
	fd, err := unix.Open(root.Path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return profile.Fail(profile.Refused)
	}
	f := os.NewFile(uintptr(fd), "empty-recovery-directory")
	defer func() {
		if f.Close() != nil {
			resultErr = profile.Fail(profile.CleanupUnknown)
		}
	}()
	var before, after, named unix.Stat_t
	validRoot := func(s unix.Stat_t) bool {
		return uint64(s.Dev) == root.Device && uint64(s.Ino) == root.Inode && s.Uid == root.OwnerUID && uint32(s.Mode)&unix.S_IFMT == unix.S_IFDIR && uint32(s.Mode)&07777 == 0700
	}
	if unix.Fstat(fd, &before) != nil || !validRoot(before) || unix.Lstat(root.Path, &named) != nil || !validRoot(named) {
		return profile.Fail(profile.Refused)
	}
	most := len(expected)
	if optional != nil {
		most += extras
	}
	names, err := f.Readdirnames(most + 1)
	if err != nil && err != io.EOF || len(names) > most {
		return profile.Fail(profile.Refused)
	}
	more, endErr := f.Readdirnames(1)
	if len(more) != 0 || endErr != io.EOF {
		return profile.Fail(profile.Refused)
	}
	sort.Strings(names)
	required := 0
	for _, name := range names {
		kind, ok := expected[name]
		if ok {
			required++
		} else if optional != nil && optional(name) {
			kind, ok = unix.S_IFREG, true
		}
		var s unix.Stat_t
		if !ok || unix.Fstatat(fd, name, &s, unix.AT_SYMLINK_NOFOLLOW) != nil || uint32(s.Mode)&unix.S_IFMT != kind || s.Uid != root.OwnerUID || kind == unix.S_IFREG && (uint32(s.Mode)&07777 != 0600 || s.Nlink != 1) || kind == unix.S_IFDIR && uint32(s.Mode)&07777 != 0700 {
			return profile.Fail(profile.Refused)
		}
		if (name == "chat-lifecycle.claim" || name == "chat-handoff.claim" || name == "computer-access.lock" || name == ".mutation-writer.lock") && s.Size != 0 {
			return profile.Fail(profile.Refused)
		}
	}
	if required != len(expected) || whole != nil && !whole(names) || ctx.Err() != nil || unix.Fstat(fd, &after) != nil || !validRoot(after) || before.Mtim != after.Mtim || before.Ctim != after.Ctim || unix.Lstat(root.Path, &named) != nil || !validRoot(named) {
		return profile.Fail(profile.Refused)
	}
	return nil
}
