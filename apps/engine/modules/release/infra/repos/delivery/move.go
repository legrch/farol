//go:build darwin || linux

package delivery

import (
	"bytes"
	"context"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/move"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	"golang.org/x/sys/unix"
)

var extractionName = regexp.MustCompile("^" + lease.Prefix + "[a-zA-Z0-9]{6}$")

// PlaceLocal borrows the operation directory passed by the supervisor.
// The caller selects only an extraction leaf, never the source or target roots.
func (r *Repo) PlaceLocal(ctx context.Context, parent *os.File, name, digest string, binding []byte) error {
	pid := os.Getppid()
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) || pid <= 1 {
		return errChanged
	}
	root := filepath.Join(account.HomeDir, "Library/Application Support/io.github.legrch.farol/installed-updates")
	return r.placeLocal(ctx, root, parent, name, digest, binding, pid)
}

func (r *Repo) placeLocal(ctx context.Context, root string, parent *os.File, name, digest string, binding []byte, pid int) error {
	if !extractionName.MatchString(name) || ctx.Err() != nil {
		return errChanged
	}
	claim, err := r.Claim(root)
	if err != nil {
		return err
	}
	defer claim.Release()
	kept, record, err := r.Ready(root)
	if err != nil || kept == nil || record.Digest != digest || kept.Preparation == nil || kept.Operation != nil || kept.Helper != nil || kept.Staged == nil || kept.ArchiveGone() {
		return errChanged
	}
	if _, refusal := selection.Readmit(kept.Saved(), signature.Pinned()); refusal != "" {
		return errChanged
	}
	op := *kept.Preparation
	if !binds(binding, op, true) && !binds(binding, op, false) {
		return errChanged
	}
	base := root
	var download *holding
	if kept.ID != "" {
		download, err = hold(root, delivery.FolderPrefix+kept.ID)
		if err != nil {
			return err
		}
		defer download.close()
		base = filepath.Join(root, delivery.FolderPrefix+kept.ID)
	}
	from, err := hold(base, name)
	if err != nil {
		return err
	}
	defer from.close()
	to, err := hold(root, op.ID)
	if err != nil {
		return err
	}
	defer to.close()
	var st unix.Stat_t
	if unix.Fstat(int(parent.Fd()), &st) != nil || !Leads(st, to.is) {
		return errChanged
	}
	leased, _, err := ReadUpTo(int(from.itself.Fd()), lease.File, lease.MaxBytes)
	l, ok := lease.Decode(leased)
	if err != nil || !ok || l.Handle != kept.Handle || l.OwnerPID != int64(pid) || l.Step == lease.Announced || !l.Consistent(base, time.Now().UnixMilli()) {
		return errChanged
	}
	fd, err := unix.Openat(int(from.itself.Fd()), verification.App, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	app := os.NewFile(uintptr(fd), verification.App)
	defer func() { _ = app.Close() }()
	if unix.Fstat(fd, &st) != nil || !Leads(st, *kept.Staged) || st.Mode&0722 != 0700 || int(st.Uid) != os.Getuid() {
		return errChanged
	}
	check := func(ctx context.Context) error {
		if ctx.Err() != nil || os.Getppid() != pid || !claim.Current(nil) || (download != nil && download.placed() != nil) || from.placed() != nil || to.placed() != nil {
			return errChanged
		}
		current, _, err := ReadUpTo(int(from.itself.Fd()), lease.File, lease.MaxBytes)
		if err != nil || !bytes.Equal(current, leased) {
			return errChanged
		}
		bound, _, err := Read(int(to.itself.Fd()), settled.Binding)
		if err != nil || !bytes.Equal(bound, binding) {
			return errChanged
		}
		ready, _, err := Read(int(to.in.Fd()), readyFile)
		if err != nil || digestOf(ready) != digest {
			return errChanged
		}
		return ctx.Err()
	}
	location := func(h *holding, leaf string) move.Location {
		return move.Location{Parent: move.Directory{File: h.itself, Identity: move.Identity{Device: h.is.Device, Inode: h.is.Inode}}, Name: leaf}
	}
	verify := func(h *holding, leaf string) error {
		actual, _, _, err := Metadata(int(h.itself.Fd()), leaf)
		if err != nil || actual != *kept.Staged {
			return errChanged
		}
		return tree.Held(ctx, h.itself, app, leaf, op.Target.Digest, func(int, string, uint64) error { return nil })
	}
	if check(ctx) != nil || verify(from, verification.App) != nil {
		return errChanged
	}
	fence := func(ctx context.Context) error {
		names, err := to.itself.Readdirnames(-1)
		if err != nil || len(names) != 1 || names[0] != settled.Binding {
			return errChanged
		}
		return check(ctx)
	}
	until, ok := ctx.Deadline()
	if !ok || !until.After(time.Now()) {
		return errChanged
	}
	action, err := move.PrepareRename(location(from, verification.App), location(to, settled.Copy), move.Identity{Device: kept.Staged.Device, Inode: kept.Staged.Inode}, until, fence)
	if err != nil {
		return err
	}
	if err := action.Run(ctx); err != nil {
		return err
	}
	if verify(to, settled.Copy) != nil || check(ctx) != nil || !r.Staged(root, op, binds(binding, op, true), *kept.Staged, settled.BeforeDispatch) {
		return errChanged
	}
	return ctx.Err()
}
