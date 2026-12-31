package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func (s *Repo) RevokeParticipant(ctx context.Context, params repo.RevokeParticipantParams) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, params.Revision)
	if err != nil {
		return err
	}
	if _, ok := n.Participants[params.ParticipantID]; !ok {
		// One removed to make room had ended: revoking it again changes nothing.
		if s.removed[params.ParticipantID] {
			return s.commit(ctx, n)
		}
		return authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store")
	}
	revoked := map[string]bool{params.ParticipantID: true}
	for changed := true; changed; {
		changed = false
		for id, p := range n.Participants {
			if !revoked[id] && revoked[p.Value.ParentParticipantID] {
				revoked[id] = true
				changed = true
			}
		}
	}
	for id := range revoked {
		p := n.Participants[id]
		p.Revoked = true
		n.Participants[id] = p
	}
	return s.commit(ctx, n)
}
