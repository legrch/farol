package grant

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func (r *Capability) WithdrawConnector(ctx context.Context, id string) error {
	before, err := r.store.Status(ctx)
	if err != nil {
		return err
	}
	if before.Revision == ^uint64(0) {
		return unavailable()
	}
	if err = r.store.RevokeParticipant(ctx, repo.RevokeParticipantParams{Revision: before.Revision, ParticipantID: id}); err != nil {
		return err
	}
	// From here the revocation has committed: every failure is unknown.
	if err = r.readWithdrawal(ctx, before.Revision+1, id); err != nil {
		return committedUnknown(err)
	}
	return nil
}

// readWithdrawal reads back a committed revocation at its exact revision.
func (r *Capability) readWithdrawal(ctx context.Context, revision uint64, id string) error {
	after, err := r.store.Status(ctx)
	if err != nil {
		return err
	}
	if after.Revision != revision {
		return unavailable()
	}
	return r.store.WithSnapshot(ctx, id, func(v authority.Snapshot) error {
		if v.Participant != nil {
			return unavailable()
		}
		return nil
	})
}
