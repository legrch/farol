//go:build unix

package verification

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/move"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
)

func location(f *folder, leaf string) move.Location {
	return move.Location{Name: leaf, Parent: move.Directory{File: f.file, Identity: move.Identity{
		Device: strconv.FormatUint(f.place.Device, 10), Inode: strconv.FormatUint(f.place.Inode, 10),
	}}}
}

func (x *extraction) ownsLease() bool {
	want, err := x.lease.lease.Encode()
	if err != nil {
		return false
	}
	got, err := steady(x.folder.root, lease.File, lease.MaxBytes, func(info unix.Stat_t) bool {
		return info.Nlink == 1 && int(info.Uid) == os.Getuid()
	})
	return err == nil && bytes.Equal(want, got)
}

// Place consumes one attempt, including a refusal before the rename. The
// operation owns only the bundle. The extraction keeps its lease and archive.
func (x *extraction) Place(ctx context.Context, id, digest string, fence func(context.Context) error) error {
	if x.attempted {
		return errChanged
	}
	x.attempted = true
	if !updater.ID(id) || fence == nil || !x.SameBundle() || !x.ownsLease() {
		return errChanged
	}
	target, err := openFolder(filepath.Join(x.parent.path, id), true)
	if err != nil {
		return err
	}
	defer target.close()
	var st unix.Stat_t
	if err := unix.Fstat(int(x.bundle.Fd()), &st); err != nil {
		return err
	}
	expected := move.Identity{Device: strconv.FormatUint(uint64(st.Dev), 10), Inode: strconv.FormatUint(st.Ino, 10)}
	check := func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		if !x.SameBundle() || !x.ownsLease() || unchanged(target) != nil {
			return errChanged
		}
		return nil
	}
	op, err := move.PrepareRename(location(x.folder, verification.App), location(target, settled.Copy), expected, x.now().Add(x.limit), check)
	if err != nil {
		return err
	}
	if err := op.Run(ctx); err != nil {
		return err
	}
	if unchanged(x.parent, x.folder, target) != nil || !x.ownsLease() {
		return errChanged
	}
	pinned, err := x.bundle.Stat()
	if err != nil {
		return err
	}
	named, err := target.root.Lstat(settled.Copy)
	if err != nil || !named.IsDir() || !os.SameFile(pinned, named) {
		return errChanged
	}
	// A stable inode alone says nothing about files replaced inside the bundle.
	if err := tree.Held(ctx, target.file, x.bundle, settled.Copy, digest, func(int, string, uint64) error { return nil }); err != nil {
		return err
	}
	if unchanged(x.parent, x.folder, target) != nil || !x.ownsLease() {
		return errChanged
	}
	return ctx.Err()
}
