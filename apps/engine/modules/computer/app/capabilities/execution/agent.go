package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type AgentQuery struct{ OwnerID, WorkspaceID, Root string }
type AgentResult struct {
	Access     authority.AgentAccess
	Generation uint64
	// GitCommonDirectory is that of the approved folder, and only where Root is
	// that folder. Empty means that the asker proves the repository itself.
	GitCommonDirectory string
}

// Agent checks the participant assigned to this slot under both live owners. The outer read
// lease fixes the call deadline and turn even across a renewal.
func (c *Capability) Agent(ctx context.Context, q AgentQuery) (*AgentResult, error) {
	var result AgentResult
	err := c.withCurrent(ctx, nil, func(_ authority.Binding, snapshot port.AccessSnapshot) error {
		if q.OwnerID == "" || snapshot.Participant.Grant.OwnerID != q.OwnerID {
			return unavailable()
		}
		result.Access = authority.AgentWork(*snapshot.Participant, *snapshot.Approval, q.WorkspaceID, q.Root, c.Clock.Now())
		result.Generation = snapshot.Approval.Generation
		if w, ok := authority.FindApproved(*snapshot.Approval, q.WorkspaceID); ok && w.Root == q.Root && w.GitMetadata != nil {
			result.GitCommonDirectory = w.GitMetadata.CommonDirectory
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}
