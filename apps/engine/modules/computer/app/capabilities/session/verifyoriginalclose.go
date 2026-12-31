package session

import "context"

// VerifyOriginalClose proves the ORIGINAL Go close acknowledgement retained
// by this endpoint owner. It does not replay Close or infer success from idle.
func (s *Capability[A]) VerifyOriginalClose(ctx context.Context, parentID, operationID, receiptDigest, backendGeneration, runtimeID string) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.admission.Leave()
	if parentID == "" || operationID == "" || receiptDigest == "" ||
		s.closed == nil || s.current != nil || s.closedParentID != parentID ||
		s.closedOperationID != operationID || s.closedDigest != receiptDigest ||
		s.closed.Binding.BackendGeneration != backendGeneration ||
		s.closed.Binding.RuntimeID != runtimeID {
		return s.unavailable()
	}
	return nil
}
