package claude

import (
	"context"
	"errors"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/pkg/durable"
)

func (r *Repo) WithdrawLaunch(ctx context.Context, value claude.Launch) error {
	return r.change(ctx, false, func(dir *durable.Dir) (bool, error) {
		current, err := read(dir)
		if err != nil || current == nil || *current != value {
			return false, err
		}
		if ctx.Err() != nil || !r.private(dir) {
			return false, domain.ErrLifecycleMarker
		}
		if err := dir.Remove(pointer); err != nil {
			return errors.Is(err, unix.EIO), domain.ErrLifecycleMarker
		}
		return true, nil
	})
}
