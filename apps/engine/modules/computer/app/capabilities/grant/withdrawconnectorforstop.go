package grant

import "context"

// The one-shot original Stop withdrawal is bound by Store to its durable
// parent intent; no ordinary Status/approval path is opened during pending C7.
func (r *Capability) WithdrawConnectorForStop(ctx context.Context, parentID, id string) error {
	if r == nil || r.store == nil {
		return unavailable()
	}
	return r.store.WithdrawOriginalStopParticipant(ctx, parentID, id)
}
