package grant

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func (r *Capability) WithSnapshot(ctx context.Context, id string, inspect func(authority.Snapshot) error) error {
	return r.store.WithSnapshot(ctx, id, inspect)
}
