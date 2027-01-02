package session

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// VerifyOriginalClose proves the ORIGINAL Go close acknowledgement retained
// by this endpoint owner. It does not replay Close or infer success from idle.
func (s *Capability[A]) VerifyOriginalClose(ctx context.Context, p capabilityport.OriginalClose) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.admission.Leave()
	if p.ParentID == "" || p.OperationID == "" || p.ReceiptDigest == "" ||
		s.closed == nil || s.current != nil || s.closedParentID != p.ParentID ||
		s.closedOperationID != p.OperationID || s.closedDigest != p.ReceiptDigest ||
		s.closed.binding.BackendGeneration != p.BackendGeneration ||
		s.closed.binding.RuntimeID != p.RuntimeID {
		return workspace.Unavailable()
	}
	return nil
}
