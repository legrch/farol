//go:build darwin || linux

package git

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Shares holds while the folder is the measured one and Git keeps its history in
// the common directory that it names.
func (f Client) Shares(ctx context.Context, root task.Root) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	now, err := f.Measure(root.Path)
	if err != nil || now.Device != root.Device || now.Inode != root.Inode {
		return domain.ErrIdentity
	}
	if _, err := f.Measure(root.GitCommonDirectory); err != nil {
		return domain.ErrIdentity
	}
	common, err := Common(ctx, root)
	if err != nil || common != root.GitCommonDirectory {
		return domain.ErrIdentity
	}
	return nil
}
