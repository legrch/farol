package grant

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

func (r *Capability) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	return r.store.WithSnapshot(ctx, params)
}
