package access

import (
	"context"
)

func (s *Repo) Status(ctx context.Context) (Status, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.check(ctx); err != nil {
		return Status{}, err
	}
	return Status{s.current.Revision, s.current.Generation, s.current.Approval != nil}, nil
}
