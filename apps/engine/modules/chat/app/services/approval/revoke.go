package approval

import (
	"context"

	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// RevokeCommand withdraws at the expected revision.
type RevokeCommand struct{ ExpectedRevision uint64 }

type RevokeResult struct{ Revision uint64 }

// Revoke always permits withdrawal at ID capacity and without consulting time.
// A no-op still checks CAS. No observation failure invents this owner decision.
func (s *Service) Revoke(ctx context.Context, cmd RevokeCommand) (*RevokeResult, error) {
	if s == nil || s.gate == nil {
		return nil, domainapproval.Invalid
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if cmd.ExpectedRevision != s.revision {
		return nil, domainapproval.Mismatch
	}
	if s.current != nil {
		s.current = nil
		s.revision++
	}
	return &RevokeResult{Revision: s.revision}, nil
}
