package approval

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Revoke always permits withdrawal at ID capacity and without consulting time.
// A no-op still checks CAS. No observation failure invents this owner decision.
func (s *Capability) Revoke(ctx context.Context, expectedRevision uint64) (revision uint64, err error) {
	if s == nil || s.gate == nil {
		return 0, domain.ErrApprovalInvalid
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.ready(ctx); err != nil {
		return 0, err
	}
	if expectedRevision != s.revision {
		return 0, domain.ErrApprovalMismatch
	}
	if s.current != nil {
		s.current = nil
		s.revision++
	}
	return s.revision, nil
}
