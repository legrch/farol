package settings

import (
	"context"
	"time"
)

// CutCommand fences the writer after a lost acknowledgement.
type CutCommand struct{}

// CutResult is done once the approval is known to be withdrawn.
type CutResult struct{ Outcome }

// Cut fences even when a lower write had already returned. The loss is marked
// at once, before the turn that withdraws the approval.
func (s *Service) Cut(ctx context.Context, _ CutCommand) (*CutResult, error) {
	s.lose()
	s.turn.lock()
	defer s.turn.unlock()
	if err := s.fence(ctx); err != nil {
		return &CutResult{s.unknown(codeWriteFailed)}, nil
	}
	return &CutResult{s.done()}, nil
}

// How long the one withdrawal of a lost writer may take.
const withdrawalLimit = 10 * time.Second
