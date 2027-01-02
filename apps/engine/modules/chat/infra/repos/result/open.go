//go:build darwin || linux

package result

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	"github.com/legrch/farol/pkg/descriptor"
)

// NewNative selects exactly create or open. Create never opens an existing child;
// open never creates a missing child/claim or repairs modes, locks or records.
func NewNative(ctx, lifetime context.Context, root Root, scope journal.Scope, limits Limits, mode string) (*Repo, error) {
	if !validResultComposition(ctx, lifetime, root, scope, limits, mode) {
		return nil, Invalid
	}
	d, err := openResultDisk(ctx, root, mode)
	if err != nil {
		return nil, err
	}
	return newResultOwner(ctx, lifetime, root, scope, limits, d)
}

func resultQualified(s unix.Stat_t, r journal.Root) bool {
	return descriptor.Private(s, unix.S_IFDIR, 0700, r.OwnerUID) && uint64(s.Dev) == r.Device && uint64(s.Ino) == r.Inode && r.Device != 0 && r.Inode != 0
}

func openResultDisk(ctx context.Context, root Root, mode string) (*resultDisk, error) {
	if root.Identity.OwnerUID != uint32(os.Geteuid()) || !filepath.IsAbs(root.Path) || filepath.Clean(root.Path) != root.Path {
		return nil, Invalid
	}
	canonical, err := filepath.EvalSymlinks(root.Path)
	if err != nil || canonical != root.Path {
		return nil, Refused
	}
	d := &resultDisk{
		root:   root,
		rootFD: -1,
		dir:    -1,
		claim:  -1,
	}
	mutated := false
	failure := func(code Code) (*resultDisk, error) {
		if mutated {
			_ = d.poison()
			code = Unknown
		}
		if d.close() != nil {
			code = Unknown
		}
		return nil, resultFailure(code, code == Unknown)
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	d.rootFD, err = unix.Open(root.Path, flags, 0)
	if err != nil {
		return failure(Refused)
	}
	d.rootMeta, err = descriptor.Stat(d.rootFD)
	if err != nil || !resultQualified(d.rootMeta, root.Identity) || d.checkRoots(false) != nil {
		return failure(Refused)
	}
	if ctx.Err() != nil {
		return failure(Unavailable)
	}
	if mode == "create" {
		// Before the first create: a fresh session owns the whole root. The lock
		// goes with d.rootFD, which close releases after the claim.
		if freshrepo.Share(ctx, d.rootFD) != nil {
			if ctx.Err() != nil {
				return failure(Unavailable)
			}
			return failure(Refused)
		}
		if err = unix.Mkdirat(d.rootFD, resultChild, 0700); err != nil {
			return failure(Refused)
		}
		mutated = true
	}
	d.dir, err = unix.Openat(d.rootFD, resultChild, flags, 0)
	if err != nil {
		return failure(Refused)
	}
	d.dirMeta, err = descriptor.Stat(d.dir)
	if err != nil || !descriptor.Private(d.dirMeta, unix.S_IFDIR, 0700, root.Identity.OwnerUID) {
		return failure(Refused)
	}
	d.childIdentity = journal.Root{
		Device:   uint64(d.dirMeta.Dev),
		Inode:    uint64(d.dirMeta.Ino),
		OwnerUID: d.dirMeta.Uid,
	}
	if !validRoots(root.Identity, d.childIdentity) || d.checkRoots(true) != nil {
		return failure(Refused)
	}
	// Claim bytes bind even an empty store to its original profile and roots.
	expected, _ := json.Marshal(resultClaimRecord{1, root.ProfileID, root.Identity, d.childIdentity})
	cf := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	if mode == "create" {
		cf |= unix.O_CREAT | unix.O_EXCL
	}
	d.claim, err = unix.Openat(d.dir, resultClaim, cf, 0600)
	if err != nil {
		return failure(Refused)
	}
	d.claimMeta, err = descriptor.Stat(d.claim)
	var named unix.Stat_t
	if err != nil || !descriptor.Private(d.claimMeta, unix.S_IFREG, 0600, root.Identity.OwnerUID) || unix.Fstatat(d.dir, resultClaim, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, d.claimMeta) {
		return failure(Refused)
	}
	if descriptor.Flock(ctx, d.claim, unix.LOCK_EX) != nil {
		return failure(Refused)
	}
	if mode == "create" {
		if d.claimMeta.Size != 0 || d.checkRoots(true) != nil {
			return failure(Unknown)
		}
		written, err := unix.Write(d.claim, expected)
		if err != nil || written != len(expected) || unix.Fsync(d.claim) != nil || unix.Fsync(d.dir) != nil || unix.Fsync(d.rootFD) != nil {
			return failure(Unknown)
		}
		d.claimMeta, err = descriptor.Stat(d.claim)
		if err != nil {
			return failure(Unknown)
		}
	}
	if d.check() != nil || ctx.Err() != nil {
		return failure(Unknown)
	}
	actual, err := d.readFile(ctx, resultClaim, len(expected))
	if err != nil || !bytes.Equal(actual, expected) {
		return failure(Unknown)
	}
	if d.check() != nil || ctx.Err() != nil {
		return failure(Unknown)
	}
	return d, nil
}
