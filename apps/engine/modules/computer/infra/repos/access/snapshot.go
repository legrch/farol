package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func (s *Repo) WithSnapshot(ctx context.Context, id string, inspect func(authority.Snapshot) error) error {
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
