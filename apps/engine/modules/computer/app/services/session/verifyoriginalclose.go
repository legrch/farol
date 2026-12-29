package session

import "context"

// VerifyOriginalCloseQuery names one original Close acknowledgement.
type VerifyOriginalCloseQuery struct {
	ParentID, OperationID, ReceiptDigest, BackendGeneration, RuntimeID string
}

// VerifyOriginalCloseResult confirms the acknowledgement.
type VerifyOriginalCloseResult struct{}

// VerifyOriginalClose proves the ORIGINAL Go close acknowledgement retained
// by this endpoint owner. It does not replay Close or infer success from idle.
func (s *Service[A]) VerifyOriginalClose(ctx context.Context, q VerifyOriginalCloseQuery) (*VerifyOriginalCloseResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if q.ParentID == "" || q.OperationID == "" || q.ReceiptDigest == "" ||
		s.closed == nil || s.current != nil || s.closedParentID != q.ParentID ||
		s.closedOperationID != q.OperationID || s.closedDigest != q.ReceiptDigest ||
		s.closed.Binding.BackendGeneration != q.BackendGeneration ||
		s.closed.Binding.RuntimeID != q.RuntimeID {
		return nil, s.unavailable()
	}
	return &VerifyOriginalCloseResult{}, nil
}
