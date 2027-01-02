package grant

import "context"

func (r *Capability) WithdrawConnector(ctx context.Context, id string) error {
	return r.store.RevokeParticipant(ctx, id)
}
