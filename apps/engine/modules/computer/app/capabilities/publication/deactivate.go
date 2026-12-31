package publication

import "context"

// Deactivate claims its operation ID, withdraws the fence and answers the new
// fence revision and the Store revision read after it. It never waits for the effects gate, so a withdrawal is
// never held back by publication or admission IO. A claim refusal, an
// exhausted fence or a Store failure is returned as is.
func (s *Capability) Deactivate(ctx context.Context, operation string) (fence, revision uint64, err error) {
	if ctx == nil || ctx.Err() != nil {
		return 0, 0, s.unavailable()
	}
	if err := s.claims(operation); err != nil {
		return 0, 0, err
	}
	fence, err = s.withdraw()
	if err != nil {
		return 0, 0, err
	}
	status, err := s.store.Status(ctx)
	if err != nil {
		return 0, 0, err
	}
	return fence, status.Revision, nil
}
