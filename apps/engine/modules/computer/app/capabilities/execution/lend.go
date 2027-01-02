package execution

import (
	"context"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Lend admits one lease of kind for one operation of another module: its
// deadline, and a check that it still holds.
func (c *Capability) Lend(ctx context.Context, kind authority.Capability) (time.Time, func(context.Context) error, error) {
	lease, err := c.Admit(ctx, kind)
	if err != nil {
		return time.Time{}, nil, err
	}
	return lease.Deadline(), func(ctx context.Context) error {
		return lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
			ParticipantID: lease.Binding().ParticipantID,
			Inspect:       func(authority.Snapshot) error { return nil },
		})
	}, nil
}
