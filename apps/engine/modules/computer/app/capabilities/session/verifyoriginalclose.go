package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// VerifyOriginalClose proves the ORIGINAL Go close acknowledgement retained
// by this endpoint owner. It does not replay Close or infer success from idle.
func (s *Capability[A]) VerifyOriginalClose(ctx context.Context, p capability.OriginalClose) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.admission.Leave()
	if p.ParentID == "" || p.OperationID == "" || p.ReceiptDigest == "" ||
		s.closed == nil || s.current != nil || s.closedParentID != p.ParentID ||
		s.closedOperationID != p.OperationID || s.closedDigest != p.ReceiptDigest ||
		s.closed.Binding.BackendGeneration != p.BackendGeneration ||
		s.closed.Binding.RuntimeID != p.RuntimeID {
		return s.unavailable()
	}
	return nil
}
