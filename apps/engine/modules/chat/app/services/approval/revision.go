package approval

import (
	"context"

	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// RevisionQuery reads the revision the next command must name.
type RevisionQuery struct{}

type RevisionResult struct{ Revision uint64 }

func (s *Service) Revision(ctx context.Context, _ RevisionQuery) (*RevisionResult, error) {
	if s == nil || s.gate == nil {
		return nil, domainapproval.Invalid
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	return &RevisionResult{Revision: s.revision}, nil
}
