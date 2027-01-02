package access

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func (s *Repo) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.check(ctx); err != nil {
		return err
	}
	if inspect == nil {
		return unavailable()
	}
	snapshot := authority.Snapshot{}
	if current, ok := s.current.Participants[id]; ok && !current.Revoked {
		p := participant(current.Value)
		snapshot.Participant = &p
		if s.current.Approval != nil {
			a := approval(*s.current.Approval)
			snapshot.Approval = &a
		}
	}
	return inspect(snapshot)
}
