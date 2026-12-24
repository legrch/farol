package session

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

// selectRetained decides, before the owner is constructed, whether this Open
// resumes the retained participant. On a match it rewrites launch to the
// retained identity; the turn correlation stays fresh. A retained participant
// that is no longer live is forgotten. A live one of another generation is
// revoked ONCE before a new admission; an unacknowledged revocation is kept,
// and refuses this Open and every later one that still reads the participant as
// live: it is never asked again, and a later read is what says that it was
// written after all. A failed liveness read refuses this Open and keeps the
// participant.
func (s *Service[A]) selectRetained(ctx context.Context, cmd OpenCommand, launch *repo.ConnectorLaunch) (bool, error) {
	if s.retained == nil {
		return false, nil
	}
	r := *s.retained
	live := false
	if err := s.journal.WithSnapshot(ctx, r.Seal.ParticipantID, func(v port.AccessSnapshot) error {
		live = v.Participant != nil && authority.SameParticipantCeiling(*v.Participant, r.Seal)
		return nil
	}); err != nil {
		return false, err
	}
	if !live {
		s.retained = nil
		return false, nil
	}
	if r.revokeErr != nil {
		return false, s.unavailable()
	}
	candidate := *launch
	candidate.Admission.Identity, candidate.Admission.AuthorityID = r.Admission.Identity, r.Admission.AuthorityID
	candidate.Participant.ParticipantID = r.Identity.ParticipantID
	if cmd.ConnectorGeneration == r.Generation && cmd.Publication == r.Publication {
		if g, err := authority.Derive(candidate.Approval, candidate.Admission, s.clock.Now()); err == nil {
			if p, err := authority.Create(*g, candidate.Participant); err == nil && authority.SameParticipantCeiling(*p, r.Seal) {
				*launch = candidate
				return true, nil
			}
		}
	}
	if err := s.root.WithdrawConnector(ctx, r.Seal.ParticipantID); err != nil {
		s.retained.revokeErr = err
		return false, err
	}
	s.retained = nil
	return false, nil
}
