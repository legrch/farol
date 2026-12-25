package access

import (
	"context"
	"errors"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ConnectorJournal is a narrow adapter over the EXISTING Store. It has no
// mutable state, registry, liveness cache or second persistence mechanism.
type ConnectorJournal struct{ store *Store }

var _ repo.ConnectorJournal = (*ConnectorJournal)(nil)

func NewConnectorJournal(store *Store) (*ConnectorJournal, error) {
	if store == nil {
		return nil, unavailable()
	}
	return &ConnectorJournal{store: store}, nil
}

func (r *ConnectorJournal) WithSnapshot(ctx context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	return r.store.WithSnapshot(ctx, id, inspect)
}

// publicationUnknown classifies a failure once Admit was attempted. A clean
// refusal from Admit proves nothing was committed and keeps its class; an error
// that already says the effect is unknown (a CommitFailure) is returned as it is.
// Everything else, including a mismatch or readback failure after Admit
// succeeded, may follow a committed participant and is unknown with the
// publication code, the cause staying reachable. cause may be nil.
func publicationUnknown(cause error) error {
	if cause != nil {
		switch kernel.Of(cause) {
		case kernel.Refused, kernel.Unavailable:
			return cause
		}
		if kernel.Marked(cause) {
			return cause
		}
	}
	return errors.Join(authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "authority-store"), cause)
}

// committedUnknown is for a failure after the Store reported a participant
// publication or withdrawal committed: the write stands whatever the cause
// says, so it is always unknown.
func committedUnknown(cause error) error {
	return errors.Join(authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "authority-store"), cause)
}

func (r *ConnectorJournal) PublishConnector(ctx context.Context, input repo.ConnectorLaunch) (repo.ConnectorPublication, error) {
	var result repo.ConnectorPublication
	if input.Host.ProfileID != r.store.binding.ProfileID {
		return result, unavailable()
	}
	var before Status
	var expected authority.Participant
	err := r.store.WithOwnerApproval(ctx, func(status Status, a *authority.Approval) error {
		if a == nil || !authority.SameApprovalPolicy(*a, input.Approval) {
			return unavailable()
		}
		g, err := authority.Derive(*a, input.Admission, r.store.clock.Now())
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
	err = r.store.WithSnapshot(ctx, expected.ParticipantID, func(v port.AccessSnapshot) error {
		if v.Participant != nil {
			return unavailable()
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	if before.Revision == ^uint64(0) {
		return result, unavailable()
	}
	p, err := r.store.Admit(ctx, before.Revision, input.Admission, input.Participant)
	if err != nil {
		return result, publicationUnknown(err)
	}
	// From here Admit has committed: every failure is unknown, never a refusal.
	if p == nil || !authority.SameParticipantCeiling(*p, expected) || !p.Grant.ExpiresAt.Equal(expected.Grant.ExpiresAt) {
		return result, committedUnknown(unavailable())
	}
	// Admit's known reply is necessary but insufficient: bind the exact revision
	// and readback under the Store gate. Never retry a revision conflict/unknown.
	err = r.store.WithOwnerApproval(ctx, func(status Status, a *authority.Approval) error {
		if status.Revision != before.Revision+1 || a == nil || !authority.SameApprovalPolicy(*a, input.Approval) {
			return unavailable()
		}
		result.Revision, result.Approval = status.Revision, a.Clone()
		return nil
	})
	if err != nil {
		return repo.ConnectorPublication{}, committedUnknown(err)
	}
	err = r.store.WithSnapshot(ctx, p.ParticipantID, func(v port.AccessSnapshot) error {
		if v.Participant == nil || v.Approval == nil || !authority.SameParticipantCeiling(*v.Participant, *p) || !v.Participant.Grant.ExpiresAt.Equal(p.Grant.ExpiresAt) || !authority.SameApprovalPolicy(*v.Approval, result.Approval) {
			return unavailable()
		}
		result.Participant = v.Participant.Clone()
		return nil
	})
	if err != nil {
		return repo.ConnectorPublication{}, committedUnknown(err)
	}
	result.OriginalPublished = true
	return result, nil
}

var _ repo.ConnectorResumer = (*ConnectorJournal)(nil)

// ResumeConnector writes nothing. It reads back the exact live participant an
// earlier owner of this connector generation published, under the unchanged
// current approval policy. Expiry is time only: execution reissues it from the
// current approval for every operation. Revoked or missing participants are
// absent from the snapshot and refuse; nothing is re-admitted or restored.
func (r *ConnectorJournal) ResumeConnector(ctx context.Context, input repo.ConnectorLaunch) (repo.ConnectorPublication, error) {
	var result repo.ConnectorPublication
	if input.Host.ProfileID != r.store.binding.ProfileID {
		return result, unavailable()
	}
	var before Status
	var expected authority.Participant
	err := r.store.WithOwnerApproval(ctx, func(status Status, a *authority.Approval) error {
		if a == nil || !authority.SameApprovalPolicy(*a, input.Approval) {
			return unavailable()
		}
		g, err := authority.Derive(*a, input.Admission, r.store.clock.Now())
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
	err = r.store.WithSnapshot(ctx, expected.ParticipantID, func(v port.AccessSnapshot) error {
		if v.Participant == nil || v.Approval == nil || !authority.SameParticipantCeiling(*v.Participant, expected) || !authority.SameApprovalPolicy(*v.Approval, input.Approval) {
			return unavailable()
		}
		result.Participant, result.Approval = v.Participant.Clone(), v.Approval.Clone()
		return nil
	})
	if err != nil {
		return repo.ConnectorPublication{}, err
	}
	// Bind the readback to one unchanged revision; a concurrent write refuses.
	after, err := r.store.Status(ctx)
	if err != nil || after.Revision != before.Revision {
		return repo.ConnectorPublication{}, unavailable()
	}
	result.Revision = after.Revision
	return result, nil
}

// The one-shot original Stop withdrawal is bound by Store to its durable
// parent intent; no ordinary Status/approval path is opened during pending C7.
func (r *ConnectorJournal) WithdrawConnectorForStop(ctx context.Context, parentID, id string) error {
	if r == nil || r.store == nil {
		return unavailable()
	}
	return r.store.WithdrawOriginalStopParticipant(ctx, parentID, id)
}

func (r *ConnectorJournal) WithdrawConnector(ctx context.Context, id string) error {
	before, err := r.store.Status(ctx)
	if err != nil {
		return err
	}
	if before.Revision == ^uint64(0) {
		return unavailable()
	}
	if err = r.store.RevokeParticipant(ctx, before.Revision, id); err != nil {
		return err
	}
	// From here the revocation has committed: every failure is unknown.
	if err = r.readWithdrawal(ctx, before.Revision+1, id); err != nil {
		return committedUnknown(err)
	}
	return nil
}

// readWithdrawal reads back a committed revocation at its exact revision.
func (r *ConnectorJournal) readWithdrawal(ctx context.Context, revision uint64, id string) error {
	after, err := r.store.Status(ctx)
	if err != nil {
		return err
	}
	if after.Revision != revision {
		return unavailable()
	}
	return r.store.WithSnapshot(ctx, id, func(v port.AccessSnapshot) error {
		if v.Participant != nil {
			return unavailable()
		}
		return nil
	})
}
