package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/pkg/descriptor"
)

// LockMutation makes the directory that only one raise at a time can make. It is
// removed by its holder alone: a holder that died leaves it, and every later
// raise and drain is refused.
func (r *Repo) LockMutation(ctx context.Context, limit time.Duration) (repoport.FenceLock, error) {
	if err := r.safe(); err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(limit); ; {
		err := unix.Mkdir(r.mutation, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EEXIST) {
			return nil, err
		}
		if !time.Now().Before(deadline) {
			return nil, domain.ErrFenceHeld
		}
		if err := wait(ctx, between); err != nil {
			return nil, err
		}
	}
	held := &lease{release: func() error {
		if err := unix.Rmdir(r.mutation); err != nil {
			return err
		}
		return r.syncRoot()
	}}
	if err := r.syncRoot(); err != nil {
		return nil, errors.Join(err, held.Release())
	}
	return held, nil
}

// safe makes the launch root and refuses one that others can reach or that is
// reached through a link.
func (r *Repo) safe() error {
	if err := os.MkdirAll(r.root, 0o700); err != nil {
		return err
	}
	var info unix.Stat_t
	if err := unix.Lstat(r.root, &info); err != nil {
		return err
	}
	if uint32(info.Mode)&unix.S_IFMT != unix.S_IFDIR || !descriptor.Owned(info) {
		return domain.ErrFenceUnsafe
	}
	if canonical, err := filepath.EvalSymlinks(r.root); err != nil || canonical != r.root {
		return domain.ErrFenceUnsafe
	}
	return nil
}
