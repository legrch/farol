package session

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// participant is the known live durable participant of one slot. A clean
// ordinary Close keeps it for the next Open of the same client and connector
// generation in this backend lifetime. Reuse requires the exact Settings
// consent receipt, the launch approval policy and the participant seal
// derived from it. The seal omits folder evidence. Both comparisons ignore
// expiry. A mismatch, owner stop, a failed slot and shutdown revoke instead.
// A later owner must Resume through its own host guard. A restart starts a new
// backend lifetime and a new participant.
type participant struct {
	Client      identity.Client
	background  *background
	Generation  string
	Publication identity.Publication
	Approval    authority.Approval
	Admission   authority.Admission
	Identity    authority.ParticipantAdmission
	Seal        authority.Participant
	revokeErr   error // a revocation was not acknowledged; only a later Open that reads the participant live asks one more
}

// selectRetained decides, before the owner is constructed, whether this Open
// resumes the retained participant. On a match it rewrites launch to the
// retained identity; the turn correlation stays fresh. A retained participant
// that is no longer live is forgotten. A live one of another generation is
// revoked once before a new admission. An unacknowledged revocation is kept and
// refuses this Open; the participant is not resumed again. A later Open reads
// the journal: it forgets a participant which is no longer live, and asks one
// revocation more for one which still is, since that read proves that nothing
// has revoked it. A failed liveness read refuses this Open and keeps the
// participant.
func (s *Capability[A]) selectRetained(ctx context.Context, cmd connector.OpenCommand, launch *capabilityport.ConnectorLaunch) (bool, error) {
	if s.retained == nil {
		return false, nil
	}
	r := *s.retained
	live := false
	if err := s.journal.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: r.Seal.ParticipantID,
		Inspect: func(v authority.Snapshot) error {
			live = v.Participant != nil && authority.SameParticipantCeiling(*v.Participant, r.Seal)
			return nil
		},
	}); err != nil {
		return false, err
	}
	if !live {
		r.background.close()
		s.retained = nil
		return false, nil
	}
	candidate := *launch
	candidate.Admission.Identity, candidate.Admission.AuthorityID = r.Admission.Identity, r.Admission.AuthorityID
	candidate.Participant.ParticipantID = r.Identity.ParticipantID
	if r.revokeErr == nil && r.Client == launch.Host.Client && cmd.ConnectorGeneration == r.Generation &&
		cmd.Publication == r.Publication && authority.SameApprovalPolicy(r.Approval, launch.Approval) {
		if g, err := authority.Derive(candidate.Approval, candidate.Admission, s.clock.Now()); err == nil {
			if p, err := authority.Create(*g, candidate.Participant); err == nil && authority.SameParticipantCeiling(*p, r.Seal) {
				*launch = candidate
				return true, nil
			}
		}
	}
	r.background.close()
	if err := s.root.WithdrawConnector(ctx, r.Seal.ParticipantID); err != nil {
		s.retained.revokeErr = err
		return false, err
	}
	s.retained = nil
	return false, nil
}

// join runs after Reconnect and the final recovery checks. A resumed slot
// must match both the original configuration and the entire policy.
func (s *Capability[A]) join(slot *Slot[A], ceiling connector.ExecutionCeiling, prior *background) (*background, error) {
	if prior != nil {
		if prior.host.ConnectionID() != slot.host.ConnectionID() || !authority.SameParticipantCeiling(prior.seal, ceiling.Participant) || !authority.SameApprovalPolicy(prior.approval, ceiling.Approval) {
			return nil, workspace.Unavailable()
		}
		return prior, nil
	}
	if ceiling.Participant.Grant.Commands != authority.FullCommands {
		return nil, nil
	}
	guarded := s.parts.Guard(capabilityport.GuardParams{
		Host:        slot.host,
		Publication: slot.publication,
		Fence:       connector.PublicationFence(slot.publication),
	})
	revoke := guarded.Revocation
	guard, ok := revoke.(capabilityport.CurrentConnectorGuard)
	if !ok {
		if revoke != nil {
			revoke.Close()
		}
		return nil, workspace.Unavailable()
	}
	return &background{
		host:     slot.host,
		seal:     ceiling.Participant.Clone(),
		approval: ceiling.Approval.Clone(),
		journal:  s.journal,
		guard:    guard,
		revoke:   revoke,
		clock:    s.clock,
	}, nil
}
