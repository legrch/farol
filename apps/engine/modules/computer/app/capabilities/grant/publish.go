package grant

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func (r *Capability) PublishConnector(ctx context.Context, input capabilityport.ConnectorLaunch) (capabilityport.ConnectorPublication, error) {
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
	// Persisted participants are never restored as positive host liveness.
	err = r.store.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: expected.ParticipantID,
		Inspect: func(v authority.Snapshot) error {
			if v.Participant != nil {
				return unavailable()
			}
			return nil
		},
	})
	if err != nil {
		return result, err
	}
	if before.Revision == ^uint64(0) {
		return result, unavailable()
	}
	p, err := r.store.AdmitParticipant(ctx, repoport.AdmitParticipantParams{
		Revision:    before.Revision,
		Admission:   input.Admission,
		Participant: input.Participant,
	})
	if err != nil {
		return result, publicationUnknown(err)
	}
	// From here Admit has committed: every failure is unknown, never a refusal.
	if p == nil || !authority.SameParticipantCeiling(*p, expected) || !p.Grant.ExpiresAt.Equal(expected.Grant.ExpiresAt) {
		return result, committedUnknown(unavailable())
	}
	// Admit's known reply is necessary but insufficient: bind the exact revision
	// and readback under the store gate. Never retry a revision conflict/unknown.
	err = r.store.WithOwnerApproval(ctx, func(status repoport.ApprovalStatus, a *authority.Approval) error {
		if status.Revision != before.Revision+1 || a == nil || !authority.SameApprovalPolicy(*a, input.Approval) {
			return unavailable()
		}
		result.Revision, result.Approval = status.Revision, a.Clone()
		return nil
	})
	if err != nil {
		return capabilityport.ConnectorPublication{}, committedUnknown(err)
	}
	err = r.store.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: p.ParticipantID,
		Inspect: func(v authority.Snapshot) error {
			if v.Participant == nil || v.Approval == nil || !authority.SameParticipantCeiling(*v.Participant, *p) || !v.Participant.Grant.ExpiresAt.Equal(p.Grant.ExpiresAt) || !authority.SameApprovalPolicy(*v.Approval, result.Approval) {
				return unavailable()
			}
			result.Participant = v.Participant.Clone()
			return nil
		},
	})
	if err != nil {
		return capabilityport.ConnectorPublication{}, committedUnknown(err)
	}
	result.OriginalPublished = true
	return result, nil
}
