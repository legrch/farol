//go:build darwin || linux

package result

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

const resultChild = "chat-results"

const resultClaim = "chat-results.claim"

const resultUnknown = "chat-results.unknown"

type resultClaimRecord struct {
	Version     uint32
	ProfileID   string
	Root        journal.Root
	StorageRoot journal.Root
}

type resultDisk struct {
	root            Root
	rootFD          int
	dir             int
	claim           int
	rootMeta        unix.Stat_t
	dirMeta         unix.Stat_t
	claimMeta       unix.Stat_t
	childIdentity   journal.Root
	closed          bool
	poisonAttempted bool
	closeErr        error
	poisonErr       error
}

func (d *resultDisk) identity() journal.Root { return d.childIdentity }

func (d *resultDisk) checkRoots(child bool) error {
	if d.closed || d.rootFD < 0 || d.root.Identity.OwnerUID != uint32(os.Geteuid()) {
		return Refused
	}
	var named, up unix.Stat_t
	root, err := descriptor.Stat(d.rootFD)
	if err != nil || !descriptor.Same(root, d.rootMeta) || !resultQualified(root, d.root.Identity) || unix.Lstat(d.root.Path, &named) != nil || !descriptor.Same(named, root) || !resultQualified(named, d.root.Identity) {
		return Refused
	}
	canonical, err := filepath.EvalSymlinks(d.root.Path)
	if err != nil || canonical != d.root.Path {
		return Refused
	}
	if !child {
		return nil
	}
	current, err := descriptor.Stat(d.dir)
	if err != nil || !descriptor.Same(current, d.dirMeta) || !resultQualified(current, d.childIdentity) || unix.Fstatat(d.rootFD, resultChild, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, current) || !resultQualified(named, d.childIdentity) || unix.Fstatat(d.dir, "..", &up, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(up, root) {
		return Refused
	}
	return nil
}

func (d *resultDisk) checkPhysical() error {
	if d.checkRoots(true) != nil || d.claim < 0 {
		return Refused
	}
	current, err := descriptor.Stat(d.claim)
	var named unix.Stat_t
	if err != nil || !descriptor.Stable(current, d.claimMeta) || !descriptor.Private(current, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) || unix.Fstatat(d.dir, resultClaim, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, current) {
		return Refused
	}
	return nil
}

func (d *resultDisk) check() error {
	if d.checkPhysical() != nil {
		return Refused
	}
	var named unix.Stat_t
	if err := unix.Fstatat(d.dir, resultUnknown, &named, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return resultFailure(Unknown, true)
	}
	return nil
}

func (d *resultDisk) inventory(ctx context.Context) ([]string, error) {
	if ctx.Err() != nil || d.check() != nil {
		return nil, resultFailure(Unknown, true)
	}
	fd, err := unix.Openat(d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, resultFailure(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), "chat-results-directory")
	opened, se := descriptor.Stat(fd)
	if se != nil || !descriptor.Same(opened, d.dirMeta) || !resultQualified(opened, d.childIdentity) {
		_ = f.Close()
		return nil, resultFailure(Unknown, true)
	}
	entries, err := f.ReadDir(2*MaxResults + 3)
	after, se := descriptor.Stat(fd)
	closed := f.Close()
	if err != nil && err != io.EOF || se != nil || !descriptor.Stable(opened, after) || closed != nil || len(entries) >= 2*MaxResults+3 {
		return nil, resultFailure(Unknown, true)
	}
	masks := make(map[string]uint8)
	claimSeen := false
	for _, entry := range entries {
		name := entry.Name()
		if name == resultClaim {
			claimSeen = true
			continue
		}
		key, kind, ok := strings.Cut(name, ".")
		if !ok || !digest.Valid(key) || (kind != "attempt" && kind != "commit") {
			return nil, resultFailure(Unknown, true)
		}
		bit := uint8(1)
		if kind == "commit" {
			bit = 2
		}
		if masks[key]&bit != 0 {
			return nil, resultFailure(Unknown, true)
		}
		masks[key] |= bit
	}
	if !claimSeen || len(masks) > MaxResults {
		return nil, resultFailure(Unknown, true)
	}
	keys := make([]string, 0, len(masks))
	for key, mask := range masks {
		if mask != 3 {
			return nil, resultFailure(Unknown, true)
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if d.check() != nil || ctx.Err() != nil {
		return nil, resultFailure(Unknown, true)
	}
	return keys, nil
}

func (d *resultDisk) readFile(ctx context.Context, name string, maximum int) ([]byte, error) {
	if ctx.Err() != nil || d.check() != nil {
		return nil, resultFailure(Unknown, true)
	}
	fd, err := unix.Openat(d.dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, resultFailure(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), "chat-result-record")
	before, err := descriptor.Stat(fd)
	var named unix.Stat_t
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) || before.Size < 1 || before.Size > int64(maximum) || unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, before) {
		_ = f.Close()
		return nil, resultFailure(Unknown, true)
	}
	raw, err := limit.Read(f, int64(maximum))
	after, se := descriptor.Stat(fd)
	ok := err == nil && se == nil && len(raw) == int(before.Size) && descriptor.Stable(before, after) && unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Stable(named, after)
	closed := f.Close()
	if !ok || closed != nil || d.check() != nil || ctx.Err() != nil {
		return nil, resultFailure(Unknown, true)
	}
	return raw, nil
}

func (d *resultDisk) read(ctx context.Context, key string) ([]byte, error) {
	if !digest.Valid(key) {
		return nil, Invalid
	}
	raw, err := d.readFile(ctx, key+".attempt", journal.MaxResultRecordBytes)
	if err != nil {
		return nil, err
	}
	commit, err := d.readFile(ctx, key+".commit", 64)
	if err != nil || !bytes.Equal(commit, []byte(digest.Of(raw))) || d.check() != nil || ctx.Err() != nil {
		return nil, resultFailure(Unknown, true)
	}
	return raw, nil
}

func (d *resultDisk) close() error {
	if d.closed {
		return d.closeErr
	}
	d.closed = true
	for _, fd := range []int{d.claim, d.dir, d.rootFD} {
		if fd >= 0 && unix.Close(fd) != nil {
			d.closeErr = resultFailure(Unknown, true)
		}
	}
	d.claim, d.dir, d.rootFD = -1, -1, -1
	return d.closeErr
}
