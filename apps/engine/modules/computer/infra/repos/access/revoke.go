package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

func (s *Repo) RevokeParticipant(ctx context.Context, id string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, s.current.Revision)
	if err != nil {
		return err
	}
	if _, ok := n.Participants[id]; ok {
		revokeFamily(n, id)
	} else if !s.removed[id] {
		// One removed to make room had ended. Its withdrawal still advances the revision.
		return authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store")
	}
	if err := s.commit(ctx, n); err != nil {
		return err
	}
	// The write stands even if the caller ended during the commit.
	if err := s.check(ctx); err != nil {
		return committedUnknown(err)
	}
	if s.current.Revision != n.Revision || !s.current.Participants[id].Revoked && !s.removed[id] {
		return committedUnknown(fault.Unavailable())
	}
	return nil
}

func revokeFamily(n document.State, participantID string) {
	revoked := map[string]bool{participantID: true}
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
}
