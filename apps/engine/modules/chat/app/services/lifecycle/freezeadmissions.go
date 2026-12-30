package lifecycle

import (
	"context"
)

// FreezeAdmissionsCommand takes nothing: the freeze covers the whole owner.
type FreezeAdmissionsCommand struct{}

type FreezeAdmissionsResult struct{}

// FreezeAdmissions is monotonic. In-flight effects may finish their original
// settlement; existing turns may finish/cancel, ACK, settle and release. New
// admission, reservation and Send are refused before any IO. There is no thaw.
func (s *Service) FreezeAdmissions(ctx context.Context, _ FreezeAdmissionsCommand) (*FreezeAdmissionsResult, error) {
	if s == nil || ctx == nil {
		return nil, Invalid
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return nil, errCancelled
	}
	s.frozen = true
	if s.unknown {
		return nil, Unsettled
	}
	return &FreezeAdmissionsResult{}, nil
}
