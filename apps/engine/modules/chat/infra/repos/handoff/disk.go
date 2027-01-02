//go:build darwin || linux

package handoff

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	"github.com/legrch/farol/pkg/descriptor"
)

const claimName = "chat-handoff.claim"
const unknownName = "chat-handoff.unknown"

type disk struct {
	roots           Roots
	parent          int
	dir             int
	claim           int
	parentMeta      unix.Stat_t
	dirMeta         unix.Stat_t
	claimMeta       unix.Stat_t
	closed          bool
	closeErr        error
	poisonAttempted bool
	poisonErr       error
	// batch returns the next names of a directory scan. Tests replace it to
	// choose the batch a name arrives in and to fail a scan midway.
	batch func(*os.File, int) ([]string, error)
}

func qualified(s unix.Stat_t, r journal.Root) bool {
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
	d := &disk{
		roots:  roots,
		parent: -1,
		dir:    -1,
		claim:  -1,
		batch:  (*os.File).Readdirnames,
	}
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
	// Before the first create: a fresh session owns the whole root. The lock goes
	// with d.dir, which close releases after the claim.
	if err := freshrepo.Share(ctx, d.dir); err != nil {
		// As below: evidence outranks an unobtained claim.
		if d.unresolved() {
			return failure(Unknown)
		}
		if ctx.Err() != nil {
			return failure(Cancelled)
		}
		return failure(Refused)
	}
	// The permanent lock is created only on a never-used root. Existing claims are
	// opened as-is; no replacement, mode repair, stale cleanup or unlink occurs.
	cf := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	// Positive evidence of an unresolved publication outranks a claim that is
	// missing or unusable: such a store is unknown, never merely refused. Under
	// a held claim only the fence is evidence: a step with one of its files may
	// be its live owner's publication in progress.
	unclaimed := func() (storage, error) {
		if d.unresolved() {
			return failure(Unknown)
		}
		return failure(Refused)
	}
	var namedClaim unix.Stat_t
	if e := unix.Fstatat(d.dir, claimName, &namedClaim, unix.AT_SYMLINK_NOFOLLOW); errors.Is(e, unix.ENOENT) {
		if err := d.inventory(ctx, 1); err != nil && ctx.Err() == nil {
			return unclaimed()
		}
		// A cancelled scan proves nothing, so it never creates the claim.
		if ctx.Err() != nil {
			if d.unresolved() {
				return failure(Unknown)
			}
			return failure(Cancelled)
		}
	} else if e != nil {
		return unclaimed()
	}
	d.claim, err = unix.Openat(d.dir, claimName, cf|unix.O_CREAT|unix.O_EXCL, 0600)
	if errors.Is(err, unix.EEXIST) {
		d.claim, err = unix.Openat(d.dir, claimName, cf, 0)
	}
	if err != nil {
		return unclaimed()
	}
	d.claimMeta, err = descriptor.Stat(d.claim)
	if err != nil || !descriptor.Private(d.claimMeta, unix.S_IFREG, 0600, uid) {
		return unclaimed()
	}
	if descriptor.Flock(ctx, d.claim, unix.LOCK_EX) != nil {
		if d.fenced() {
			return failure(Unknown)
		}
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
	return nil
}

func stepName(index int, kind string) string {
	return fmt.Sprintf("chat-handoff-%04d.%s", index, kind)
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
