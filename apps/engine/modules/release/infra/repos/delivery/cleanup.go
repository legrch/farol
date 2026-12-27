//go:build darwin || linux

package delivery

import (
	"bytes"
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"golang.org/x/sys/unix"
)

// CleanLocal requires the original extraction descriptor and lease.
func (r *Repo) CleanLocal(ctx context.Context, parent *os.File, name, handle string) error {
	pid := os.Getppid()
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) || pid <= 1 {
		return errChanged
	}
	root := filepath.Join(account.HomeDir, "Library/Application Support/io.github.legrch.farol/installed-updates")
	return r.cleanLocal(ctx, root, parent, name, handle, pid)
}

func (r *Repo) cleanLocal(ctx context.Context, root string, parent *os.File, name, handle string, pid int) error {
	if !extractionName.MatchString(name) || filepath.Clean(handle) != handle || filepath.Base(filepath.Dir(handle)) != "github-updates" || ctx.Err() != nil {
		return errChanged
	}
	owner, err := r.Claim(root)
	if err != nil {
		return err
	}
	defer owner.Release()
	base := filepath.Dir(filepath.Dir(handle))
	var download *holding
	if base != root {
		leaf := filepath.Base(base)
		id, ok := strings.CutPrefix(leaf, delivery.FolderPrefix)
		if !ok || !updater.ID(id) || filepath.Dir(base) != root {
			return errChanged
		}
		download, err = hold(root, leaf)
		if err != nil {
			return err
		}
		defer download.close()
	}
	extraction, err := hold(base, name)
	if err != nil {
		return err
	}
	defer extraction.close()
	var st unix.Stat_t
	if parent == nil || unix.Fstat(int(parent.Fd()), &st) != nil || !Leads(st, extraction.is) {
		return errChanged
	}
	at := int(extraction.itself.Fd())
	raw, _, err := ReadUpTo(at, lease.File, lease.MaxBytes)
	l, ok := lease.Decode(raw)
	if err != nil || !ok || !l.Consistent(base, time.Now().UnixMilli()) || l.Handle != handle || l.OwnerPID != int64(pid) || l.Step == lease.Announced {
		return errChanged
	}
	// A reused PID is also a reason to defer to startup reconciliation.
	for _, child := range l.Children {
		if child.PID > 1<<31-1 || unix.Kill(int(child.PID), 0) != unix.ESRCH {
			return errChanged
		}
	}
	current := func() bool {
		return ctx.Err() == nil && os.Getppid() == pid && owner.Current(nil) && (download == nil || download.placed() == nil) && extraction.placed() == nil
	}
	owned := func() bool {
		seen, _, err := ReadUpTo(at, lease.File, lease.MaxBytes)
		return err == nil && bytes.Equal(raw, seen) && current()
	}
	names, err := extraction.itself.Readdirnames(-1)
	if err != nil || !owned() {
		return errChanged
	}
	for _, entry := range names {
		if entry == lease.File {
			continue
		}
		if !owned() {
			return errChanged
		}
		if err := r.system.clear(extraction.below, entry); err != nil {
			return err
		}
	}
	if r.system.sync(extraction.itself) != nil || !owned() {
		return errChanged
	}
	if r.system.unlink(at, lease.File, 0) != nil || r.system.sync(extraction.itself) != nil || !current() {
		return errChanged
	}
	if r.system.unlink(int(extraction.in.Fd()), name, unix.AT_REMOVEDIR) != nil {
		return errChanged
	}
	return r.system.sync(extraction.in)
}
