//go:build darwin || linux

package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"golang.org/x/sys/unix"
)

// CheckVacant inspects only the three borrowed parents. The profile graph,
// promotion lease and shared slot must still be the originals on return.
func (o *LocalOwners) CheckVacant(ctx context.Context, root, slot string) error {
	if _, err := o.OfflineOwnership(ctx, root, slot); err != nil {
		return err
	}
	if err := checkVacant(ctx, o.local.state, o.local.update, o.local.applications); err != nil {
		return err
	}
	return o.Check(ctx)
}

// This is the first-import policy. Merely seeing an intent blocks admission,
// even if it is unreadable, malformed, or a link to a missing file.
func checkVacant(ctx context.Context, state, update, applications *os.File) (result error) {
	if ctx == nil || ctx.Err() != nil || state == nil || update == nil || applications == nil {
		return fail(false)
	}
	var info unix.Stat_t
	if err := unix.Fstat(int(update.Fd()), &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFDIR || info.Uid != uint32(os.Geteuid()) || info.Mode&0077 != 0 {
		return fail(false, err)
	}
	// An independent open starts at offset zero on every observation.
	fd, err := unix.Openat(int(update.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail(false, err)
	}
	scan := os.NewFile(uintptr(fd), "update intents")
	defer func() { result = join(false, result, scan.Close()) }()
	for {
		if ctx.Err() != nil {
			return fail(false, ctx.Err())
		}
		names, e := scan.Readdirnames(64)
		for _, name := range names {
			if strings.HasPrefix(name, ".retiring-record-") {
				return fail(false)
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return fail(false, e)
		}
	}
	// Use named no-follow observations for exact entries, including on
	// case-insensitive volumes. No intent is ever opened or retired here.
	absent := func(parent *os.File, names ...string) bool {
		for _, name := range names {
			var st unix.Stat_t
			if !errors.Is(unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) {
				return false
			}
		}
		return true
	}
	// Match the existing installer sidecar for the same slot in either location.
	repair := filepath.Base(install.Slot) + ".repair.json"
	// A replacement that maintenance began outside this command stands in the state.
	if !absent(state, "installed-replacement.pending") ||
		!absent(update, "ready.json", "restore-pending.json", "download-pending.json", "package-cleanup-pending.json", ".ready-exchange", ".retiring-interrupted") ||
		!absent(applications, repair, ".farol-closed-repair.json") || ctx.Err() != nil {
		return fail(false)
	}
	return nil
}
