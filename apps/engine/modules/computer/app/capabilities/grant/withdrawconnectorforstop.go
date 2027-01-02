package grant

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// The one-shot original Stop withdrawal is bound by Store to its durable
// parent intent; no ordinary Status/approval path is opened during pending C7.
func (r *Capability) WithdrawConnectorForStop(ctx context.Context, params capabilityport.WithdrawConnectorForStopParams) error {
	parentID := params.ParentID
	id := params.ParticipantID

	if r == nil || r.store == nil {
		return unavailable()
	}
	return r.store.WithdrawOriginalStopParticipant(ctx, repoport.WithdrawOriginalStopParticipantParams{
		ParentID:      parentID,
		ParticipantID: id,
	})
}
