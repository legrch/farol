//go:build darwin || linux

package result

import (
	"bytes"
	"context"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/pkg/descriptor"
)

func (d *resultDisk) write(ctx context.Context, name string, raw []byte) error {
	if ctx.Err() != nil || d.check() != nil {
		return resultFailure(Unknown, true)
	}
	fd, err := unix.Openat(d.dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return resultFailure(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), "chat-result-publication")
	before, err := descriptor.Stat(fd)
	var named unix.Stat_t
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) || before.Size != 0 || unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, before) || d.check() != nil {
		_ = f.Close()
		return resultFailure(Unknown, true)
	}
	written, we := f.Write(raw)
	synced := f.Sync()
	after, se := descriptor.Stat(fd)
	ok := we == nil && written == len(raw) && synced == nil && se == nil && descriptor.Same(before, after) && descriptor.Private(after, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) && after.Size == int64(len(raw)) && unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Stable(named, after)
	closed := f.Close()
	if !ok || closed != nil || unix.Fsync(d.dir) != nil || d.check() != nil || ctx.Err() != nil {
		return resultFailure(Unknown, true)
	}
	readback, err := d.readFile(ctx, name, len(raw))
	if err != nil || !bytes.Equal(readback, raw) {
		return resultFailure(Unknown, true)
	}
	return nil
}

func (d *resultDisk) append(ctx context.Context, key string, raw []byte) error {
	if !digest.Valid(key) || len(raw) == 0 || len(raw) > journal.MaxResultRecordBytes {
		return Invalid
	}
	if err := d.write(ctx, key+".attempt", raw); err != nil {
		return err
	}
	return d.write(ctx, key+".commit", []byte(digest.Of(raw)))
}

// poison ignores caller cancellation: it is a single bounded best-effort fence.
// It cannot guarantee durability under arbitrary storage/power failure.
func (d *resultDisk) poison() error {
	if d.poisonAttempted {
		return d.poisonErr
	}
	d.poisonAttempted = true
	failed := func() error { d.poisonErr = resultFailure(Unknown, true); return d.poisonErr }
	if d.checkPhysical() != nil {
		return failed()
	}
	fd, err := unix.Openat(d.dir, resultUnknown, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	// Even a malformed/preexisting marker fences open; do not repair it or claim
	// this owner established its durability.
	if err != nil {
		return failed()
	}
	f := os.NewFile(uintptr(fd), "chat-result-unknown")
	before, err := descriptor.Stat(fd)
	var named unix.Stat_t
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) || before.Size != 0 || unix.Fstatat(d.dir, resultUnknown, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, before) || d.checkPhysical() != nil {
		_ = f.Close()
		return failed()
	}
	written, we := f.Write([]byte("UNKNOWN"))
	synced := f.Sync()
	after, se := descriptor.Stat(fd)
	ok := we == nil && written == 7 && synced == nil && se == nil && descriptor.Same(before, after) && descriptor.Private(after, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) && after.Size == 7 && unix.Fstatat(d.dir, resultUnknown, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Stable(named, after)
	closed := f.Close()
	if !ok || closed != nil || unix.Fsync(d.dir) != nil || d.checkPhysical() != nil {
		return failed()
	}
	// Read the marker without check(), which intentionally refuses any marker.
	fd, err = unix.Openat(d.dir, resultUnknown, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return failed()
	}
	f = os.NewFile(uintptr(fd), "chat-result-unknown-readback")
	before, se = descriptor.Stat(fd)
	if se != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) || before.Size != 7 || unix.Fstatat(d.dir, resultUnknown, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, before) || d.checkPhysical() != nil {
		_ = f.Close()
		return failed()
	}
	raw, re := io.ReadAll(io.LimitReader(f, 8))
	after, ae := descriptor.Stat(fd)
	ok = se == nil && ae == nil && re == nil && descriptor.Private(before, unix.S_IFREG, 0600, d.root.Identity.OwnerUID) && descriptor.Stable(before, after) && unix.Fstatat(d.dir, resultUnknown, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Stable(named, after) && bytes.Equal(raw, []byte("UNKNOWN"))
	closed = f.Close()
	if !ok || closed != nil || d.checkPhysical() != nil {
		return failed()
	}
	return nil
}
