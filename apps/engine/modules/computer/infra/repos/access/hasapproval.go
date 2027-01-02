package access

import (
	"context"
)

// HasApproval says whether this Store ever held an approval. A revocation keeps
// the answer, and so does a pending continuity transition, which fences grants
// and not this history.
func (s *Repo) HasApproval(ctx context.Context) (bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return false, err
	}
	return s.current.SeenApproval, nil
}
