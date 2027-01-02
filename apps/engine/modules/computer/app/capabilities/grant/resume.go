package grant

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ResumeConnector writes nothing. It reads back the exact live participant an
// earlier owner of this connector generation published, under the unchanged
// current approval policy. Expiry is time only: execution reissues it from the
// current approval for every operation. Revoked or missing participants are
// absent from the snapshot and refuse; nothing is re-admitted or restored.
func (r *Capability) ResumeConnector(ctx context.Context, input capabilityport.ConnectorLaunch) (capabilityport.ConnectorPublication, error) {
	var result capabilityport.ConnectorPublication
	if !input.Host.Client.Valid() || input.Host.ProfileID != r.profileID {
		return result, unavailable()
	}
	var before repoport.ApprovalStatus
	var expected authority.Participant
	err := r.store.WithOwnerApproval(ctx, func(status repoport.ApprovalStatus, a *authority.Approval) error {
		if a == nil || !authority.SameApprovalPolicy(*a, input.Approval) {
			return unavailable()
		}
		g, err := authority.Derive(*a, input.Admission, r.clock.Now())
		if err != nil {
			return err
		}
		p, err := authority.Create(*g, input.Participant)
		if err != nil {
			return err
		}
		expected, before = p.Clone(), status
		return nil
	})
	if err != nil {
		return result, err
	}
	err = r.store.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: expected.ParticipantID,
		Inspect: func(v authority.Snapshot) error {
			if v.Participant == nil || v.Approval == nil || !authority.SameParticipantCeiling(*v.Participant, expected) || !authority.SameApprovalPolicy(*v.Approval, input.Approval) {
				return unavailable()
			}
			result.Participant, result.Approval = v.Participant.Clone(), v.Approval.Clone()
			return nil
		},
	})
	if err != nil {
		return capabilityport.ConnectorPublication{}, err
	}
	// Bind the readback to one unchanged revision; a concurrent write refuses.
	after, err := r.store.ReadApprovalStatus(ctx)
	if err != nil || after.Revision != before.Revision {
		return capabilityport.ConnectorPublication{}, unavailable()
	}
	result.Revision = after.Revision
	return result, nil
}
