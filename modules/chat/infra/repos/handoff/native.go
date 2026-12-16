//go:build darwin || linux

package handoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

const claimName = "chat-handoff.claim"
const unknownName = "chat-handoff.unknown"

// pendingName is the pending-delivery barrier of one provisional Terminated
// publication. It keeps the chat-handoff prefix, so a binary that predates it
// refuses it as an unexpected handoff artifact in its own inventory.
const pendingName = "chat-handoff.pending"

type disk struct {
	roots                          Roots
	parent, dir, claim             int
	parentMeta, dirMeta, claimMeta unix.Stat_t
	closed                         bool
	closeErr                       error
	poisonAttempted                bool
	poisonErr                      error
	// pending is the identity of the barrier this handle created and has not
	// cleared. Only this handle, under its exclusive claim, reads past it.
	pending *unix.Stat_t
}

func qualified(s unix.Stat_t, r port.JournalRoot) bool {
	return descriptor.Private(s, unix.S_IFDIR, 0700, r.OwnerUID) && uint64(s.Dev) == r.Device && uint64(s.Ino) == r.Inode && r.Device != 0 && r.Inode != 0
}
func openDisk(ctx context.Context, roots Roots) (storage, error) {
	uid := uint32(os.Geteuid())
	if roots.ProfileID == "" || len(roots.ProfileID) > 120 || roots.Parent.Identity.OwnerUID != uid || roots.Chat.Identity.OwnerUID != uid || roots.Parent.Identity == roots.Chat.Identity || roots.Parent.Identity.Device != roots.Chat.Identity.Device || !filepath.IsAbs(roots.Parent.Path) || filepath.Clean(roots.Parent.Path) != roots.Parent.Path || roots.Chat.Path != filepath.Join(roots.Parent.Path, "chat") {
		return nil, fail(Invalid, false)
	}
	// Boot additionally qualifies the full ancestor chain. Here no symlink in the
	// supplied spelling may be normalized into the selected root.
	canonical, err := filepath.EvalSymlinks(roots.Parent.Path)
	if err != nil || canonical != roots.Parent.Path {
		return nil, fail(Refused, false)
	}
	d := &disk{roots: roots, parent: -1, dir: -1, claim: -1}
	failure := func(c Code) (storage, error) {
		if d.close() != nil {
			return nil, fail(Unknown, true)
		}
		return nil, fail(c, c == Unknown)
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	d.parent, err = unix.Open(roots.Parent.Path, flags, 0)
	if err != nil {
		return failure(Refused)
	}
	d.parentMeta, err = descriptor.Stat(d.parent)
	if err != nil || !qualified(d.parentMeta, roots.Parent.Identity) {
		return failure(Refused)
	}
	d.dir, err = unix.Openat(d.parent, "chat", flags, 0)
	if err != nil {
		return failure(Refused)
	}
	d.dirMeta, err = descriptor.Stat(d.dir)
	if err != nil || !qualified(d.dirMeta, roots.Chat.Identity) {
		return failure(Refused)
	}
	if ctx.Err() != nil {
		return failure(Cancelled)
	}
	// The permanent lock is created only on a never-used root. Existing claims are
	// opened as-is; no replacement, mode repair, stale cleanup or unlink occurs.
	cf := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	var namedClaim unix.Stat_t
	if e := unix.Fstatat(d.dir, claimName, &namedClaim, unix.AT_SYMLINK_NOFOLLOW); errors.Is(e, unix.ENOENT) {
		if d.inventory(1) != nil {
			return failure(Refused)
		}
	} else if e != nil {
		return failure(Refused)
	}
	d.claim, err = unix.Openat(d.dir, claimName, cf|unix.O_CREAT|unix.O_EXCL, 0600)
	if errors.Is(err, unix.EEXIST) {
		d.claim, err = unix.Openat(d.dir, claimName, cf, 0)
	}
	if err != nil {
		return failure(Refused)
	}
	d.claimMeta, err = descriptor.Stat(d.claim)
	if err != nil || !descriptor.Private(d.claimMeta, unix.S_IFREG, 0600, uid) {
		return failure(Refused)
	}
	if unix.Flock(d.claim, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return failure(Refused)
	}
	if unix.Fsync(d.claim) != nil || unix.Fsync(d.dir) != nil || d.check() != nil || ctx.Err() != nil {
		return failure(Unknown)
	}
	return d, nil
}
func (d *disk) check() error {
	if d.closed || d.parent < 0 || d.dir < 0 || d.claim < 0 {
		return fail(Unavailable, false)
	}
	var named, up unix.Stat_t
	p, e := descriptor.Stat(d.parent)
	if e != nil || !descriptor.Same(p, d.parentMeta) || !qualified(p, d.roots.Parent.Identity) || unix.Lstat(d.roots.Parent.Path, &named) != nil || !descriptor.Same(named, p) || !qualified(named, d.roots.Parent.Identity) {
		return fail(Refused, false)
	}
	c, e := descriptor.Stat(d.dir)
	if e != nil || !descriptor.Same(c, d.dirMeta) || !qualified(c, d.roots.Chat.Identity) || unix.Fstatat(d.parent, "chat", &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, c) || !qualified(named, d.roots.Chat.Identity) || unix.Fstatat(d.dir, "..", &up, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(up, p) {
		return fail(Refused, false)
	}
	claim, e := descriptor.Stat(d.claim)
	if e != nil || !descriptor.Same(claim, d.claimMeta) || !descriptor.Private(claim, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) || unix.Fstatat(d.dir, claimName, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, claim) || !descriptor.Private(named, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
		return fail(Refused, false)
	}
	canonical, e := filepath.EvalSymlinks(d.roots.Parent.Path)
	if e != nil || canonical != d.roots.Parent.Path {
		return fail(Refused, false)
	}
	if err := unix.Fstatat(d.dir, unknownName, &named, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return fail(Unknown, true)
	} else if !errors.Is(err, unix.ENOENT) {
		return fail(Unknown, true)
	}
	// An unresolved pending-delivery barrier is UNKNOWN to every handle but the
	// one that created it: the host never confirmed the provisional Terminated
	// publication, whether or not the stage itself became durable. A store
	// without a barrier is read as before. That includes a Terminated stage that
	// a build predating the barrier recorded: during the update that installs
	// this check, the retiring old build records its own terminal, so that one
	// transition keeps the unconfirmed-reply gap; every later one is barriered.
	if err := unix.Fstatat(d.dir, pendingName, &named, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if d.pending == nil || !descriptor.Same(named, *d.pending) || !descriptor.Private(named, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
			return fail(Unknown, true)
		}
	} else if !errors.Is(err, unix.ENOENT) || d.pending != nil {
		return fail(Unknown, true)
	}
	return nil
}
func pendingBarrier(index int, digest [32]byte) []byte {
	return []byte(fmt.Sprintf("%04d:%s", index, hex.EncodeToString(digest[:])))
}
func stepName(index int, kind string) string { return fmt.Sprintf("chat-handoff-%04d.%s", index, kind) }
func (d *disk) readFile(name string, maximum int) ([]byte, bool, error) {
	fd, err := unix.Openat(d.dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fail(Refused, false)
	}
	f := os.NewFile(uintptr(fd), name)
	before, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) || before.Size < 1 || before.Size > int64(maximum) {
		f.Close()
		return nil, false, fail(Unknown, true)
	}
	raw, err := limit.Read(f, int64(maximum))
	after, se := descriptor.Stat(fd)
	var named unix.Stat_t
	ok := err == nil && se == nil && descriptor.Stable(before, after) && unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Stable(named, after)
	closed := f.Close()
	if !ok || closed != nil {
		return nil, false, fail(Unknown, true)
	}
	return raw, true, nil
}
func (d *disk) read(ctx context.Context, index int) ([]byte, bool, error) {
	if ctx.Err() != nil || d.check() != nil {
		return nil, false, fail(Unknown, true)
	}
	raw, attempt, err := d.readFile(stepName(index, "attempt"), maxBytes)
	if err != nil {
		return nil, false, err
	}
	committed, commit, err := d.readFile(stepName(index, "commit"), 64)
	if err != nil {
		return nil, false, err
	}
	if !attempt && !commit {
		if d.inventory(index) != nil {
			return nil, false, fail(Unknown, true)
		}
		return nil, false, nil
	}
	if !attempt || !commit {
		return nil, false, fail(Unknown, true)
	}
	sum := sha256.Sum256(raw)
	if !bytes.Equal(committed, []byte(hex.EncodeToString(sum[:]))) {
		return nil, false, fail(Unknown, true)
	}
	if d.check() != nil || ctx.Err() != nil {
		return nil, false, fail(Unknown, true)
	}
	return raw, true, nil
}
func (d *disk) write(ctx context.Context, name string, raw []byte) error {
	if ctx.Err() != nil || d.check() != nil {
		return fail(Unknown, true)
	}
	fd, err := unix.Openat(d.dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return fail(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), name)
	meta, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(meta, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
		f.Close()
		return fail(Unknown, true)
	}
	if name == pendingName {
		// The barrier exists from here on; this handle owns it, others refuse it.
		d.pending = &meta
	}
	n, e := f.Write(raw)
	ok := e == nil && n == len(raw) && f.Sync() == nil
	closed := f.Close()
	if !ok || closed != nil || unix.Fsync(d.dir) != nil || d.check() != nil || ctx.Err() != nil {
		return fail(Unknown, true)
	}
	visible, present, e := d.readFile(name, len(raw))
	if e != nil || !present || !bytes.Equal(visible, raw) {
		return fail(Unknown, true)
	}
	return nil
}

// poison is a one-shot best-effort additional durable fence. Partial attempt or
// commit files already block reopening. No failed operation is retried/cleaned.
func (d *disk) poison() error {
	if d.poisonAttempted {
		return d.poisonErr
	}
	d.poisonAttempted = true
	current, err := descriptor.Stat(d.dir)
	if err != nil || !descriptor.Same(current, d.dirMeta) || !qualified(current, d.roots.Chat.Identity) {
		d.poisonErr = fail(Unknown, true)
		return d.poisonErr
	}
	fd, err := unix.Openat(d.dir, unknownName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if errors.Is(err, unix.EEXIST) {
		return nil
	}
	if err != nil {
		d.poisonErr = fail(Unknown, true)
		return d.poisonErr
	}
	f := os.NewFile(uintptr(fd), unknownName)
	meta, e := descriptor.Stat(fd)
	if e != nil || !descriptor.Private(meta, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
		f.Close()
		d.poisonErr = fail(Unknown, true)
		return d.poisonErr
	}
	n, e := f.Write([]byte("UNKNOWN"))
	ok := e == nil && n == 7 && f.Sync() == nil
	closed := f.Close()
	if !ok || closed != nil || unix.Fsync(d.dir) != nil {
		d.poisonErr = fail(Unknown, true)
	}
	return d.poisonErr
}
func (d *disk) append(ctx context.Context, index int, raw []byte) (err error) {
	if index < 1 || index > maxSteps || len(raw) > maxBytes {
		return fail(Invalid, false)
	}
	if err = d.write(ctx, stepName(index, "attempt"), raw); err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	return d.write(ctx, stepName(index, "commit"), []byte(hex.EncodeToString(sum[:])))
}

// pend durably creates the pending-delivery barrier for the Terminated step
// index whose record bytes hash to digest, before that step is written.
func (d *disk) pend(ctx context.Context, index int, digest [32]byte) error {
	if index < 1 || index > maxSteps || d.pending != nil {
		return fail(Invalid, false)
	}
	return d.write(ctx, pendingName, pendingBarrier(index, digest))
}

// deliver clears this handle's own barrier after the host confirmed the reply.
// Only the exact barrier name is removed, relative to the held Chat directory,
// and only while it is still the file this handle created with the exact
// index and digest. Any failure leaves the outcome UNKNOWN; a barrier that may
// remain keeps every other handle refused.
func (d *disk) deliver(index int, digest [32]byte) error {
	if d.pending == nil || d.check() != nil {
		return fail(Unknown, true)
	}
	want := pendingBarrier(index, digest)
	raw, present, err := d.readFile(pendingName, len(want))
	var named unix.Stat_t
	if err != nil || !present || !bytes.Equal(raw, want) || unix.Fstatat(d.dir, pendingName, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, *d.pending) || !descriptor.Private(named, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
		return fail(Unknown, true)
	}
	if unix.Unlinkat(d.dir, pendingName, 0) != nil {
		return fail(Unknown, true)
	}
	d.pending = nil
	if unix.Fsync(d.dir) != nil {
		return fail(Unknown, true)
	}
	if err := unix.Fstatat(d.dir, pendingName, &named, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return fail(Unknown, true)
	}
	return d.check()
}
func (d *disk) close() error {
	if d.closed {
		return d.closeErr
	}
	d.closed = true
	for _, fd := range []int{d.claim, d.dir, d.parent} {
		if fd >= 0 {
			d.closeErr = errors.Join(d.closeErr, unix.Close(fd))
		}
	}
	d.claim, d.dir, d.parent = -1, -1, -1
	return d.closeErr
}

// inventory bounds names and refuses gaps, orphan commits, unexpected handoff
// artifacts, or a removed claim followed by retained evidence. Unrelated Chat
// files are not decoded, modified or treated as retirement evidence.
func (d *disk) inventory(firstMissing int) error {
	fd, err := unix.Openat(d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), "chat-handoff-directory")
	entries, err := f.ReadDir(2*maxSteps + 128)
	closed := f.Close()
	if err != nil && err != io.EOF || closed != nil || len(entries) >= 2*maxSteps+128 {
		return fail(Unknown, true)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "chat-handoff") {
			continue
		}
		if name == claimName {
			continue
		}
		if name == unknownName {
			return fail(Unknown, true)
		}
		if name == pendingName {
			// check() already required that this handle owns it.
			if d.pending == nil {
				return fail(Unknown, true)
			}
			continue
		}
		suffix := strings.TrimPrefix(name, "chat-handoff-")
		parts := strings.Split(suffix, ".")
		if len(parts) != 2 || (parts[1] != "attempt" && parts[1] != "commit") {
			return fail(Unknown, true)
		}
		index, err := strconv.Atoi(parts[0])
		if err != nil || index < 1 || index > maxSteps || name != stepName(index, parts[1]) || index >= firstMissing {
			return fail(Unknown, true)
		}
	}
	return nil
}
