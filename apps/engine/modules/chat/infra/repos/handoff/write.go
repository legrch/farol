//go:build darwin || linux

package handoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// exclusive creates name, private and new, and returns it open.
func (d *disk) exclusive(ctx context.Context, name string, mode int) (*os.File, error) {
	if ctx.Err() != nil || d.check() != nil {
		return nil, fail(Unknown, true)
	}
	fd, err := unix.Openat(d.dir, name, mode|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, fail(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), name)
	meta, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(meta, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) {
		f.Close()
		return nil, fail(Unknown, true)
	}
	return f, nil
}

// settle syncs the directory entry of a written and synced name and reads it
// back.
func (d *disk) settle(ctx context.Context, name string, raw []byte) error {
	if unix.Fsync(d.dir) != nil || d.check() != nil || ctx.Err() != nil {
		return fail(Unknown, true)
	}
	visible, present, e := d.readFile(name, len(raw))
	if e != nil || !present || !bytes.Equal(visible, raw) {
		return fail(Unknown, true)
	}
	return nil
}
func (d *disk) write(ctx context.Context, name string, raw []byte) error {
	f, err := d.exclusive(ctx, name, unix.O_WRONLY)
	if err != nil {
		return err
	}
	n, e := f.Write(raw)
	ok := e == nil && n == len(raw) && f.Sync() == nil
	closed := f.Close()
	if !ok || closed != nil {
		return fail(Unknown, true)
	}
	return d.settle(ctx, name, raw)
}

// attempt is a durable attempt without its commit. Its original descriptor
// stays open, so no replacement can take its identity.
type attempt struct {
	disk  *disk
	index int
	raw   []byte
	file  *os.File
	meta  unix.Stat_t
}

func (d *disk) prepare(ctx context.Context, index int, raw []byte) (staged, error) {
	if index < 1 || index > maxSteps || len(raw) > maxBytes {
		return nil, fail(Invalid, false)
	}
	name := stepName(index, "attempt")
	f, err := d.exclusive(ctx, name, unix.O_RDWR)
	if err != nil {
		return nil, err
	}
	a := &attempt{disk: d, index: index, raw: bytes.Clone(raw), file: f}
	n, e := f.Write(raw)
	ok := e == nil && n == len(raw) && f.Sync() == nil
	a.meta, err = descriptor.Stat(int(f.Fd()))
	if !ok || err != nil || d.settle(ctx, name, raw) != nil || a.verify(ctx) != nil {
		f.Close()
		return nil, fail(Unknown, true)
	}
	return a, nil
}

// verify requires the name to be still the held file, private and unchanged
// since it was synced, with exactly the prepared bytes; no commit; and no
// handoff artifact after this step.
func (a *attempt) verify(ctx context.Context) error {
	d := a.disk
	if a.file == nil || d.check() != nil || d.inventory(ctx, a.index+1) != nil {
		return fail(Unknown, true)
	}
	var named unix.Stat_t
	if err := unix.Fstatat(d.dir, stepName(a.index, "commit"), &named, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return fail(Unknown, true)
	}
	held, err := descriptor.Stat(int(a.file.Fd()))
	if err != nil || !descriptor.Stable(held, a.meta) || !descriptor.Private(held, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) || unix.Fstatat(d.dir, stepName(a.index, "attempt"), &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(named, held) || held.Size != int64(len(a.raw)) {
		return fail(Unknown, true)
	}
	visible := make([]byte, len(a.raw))
	if _, err := a.file.ReadAt(visible, 0); err != nil || !bytes.Equal(visible, a.raw) {
		return fail(Unknown, true)
	}
	return nil
}
func (a *attempt) commit(ctx context.Context) error {
	sum := sha256.Sum256(a.raw)
	return a.disk.write(ctx, stepName(a.index, "commit"), []byte(hex.EncodeToString(sum[:])))
}
func (a *attempt) release() error {
	if a.file == nil {
		return nil
	}
	f := a.file
	a.file = nil
	return f.Close()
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
