package publication

import "context"

// DeactivateCommand withdraws the fence under one operation ID.
type DeactivateCommand struct {
	OperationID string
}

// DeactivateResult is the new fence revision and the Store revision read
// after it.
type DeactivateResult struct {
	Fence, StoreRevision uint64
}

// Deactivate claims its operation ID, withdraws the fence and reads the
// Store revision. It never waits for the effects gate, so a withdrawal is
// never held back by publication or admission IO. A claim refusal, an
// exhausted fence or a Store failure is returned as is.
func (s *Service) Deactivate(ctx context.Context, cmd DeactivateCommand) (*DeactivateResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.unavailable()
	}
	if err := s.claims.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	fence, err := s.withdraw()
	if err != nil {
		return nil, err
	}
	status, err := s.store.Status(ctx)
	if err != nil {
		return nil, err
	}
	return &DeactivateResult{Fence: fence, StoreRevision: status.Revision}, nil
}
