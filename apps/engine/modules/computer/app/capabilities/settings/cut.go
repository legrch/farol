package settings

import (
	"context"
	"time"
)

// Cut fences the writer after a lost acknowledgement, even when a lower write had
// already returned. The loss is marked at once, before the turn that withdraws the
// approval. It is done once the approval is known to be withdrawn.
func (s *Capability) Cut(ctx context.Context) Outcome {
	s.lose()
	s.turn.lock()
	defer s.turn.unlock()
	if err := s.fence(ctx); err != nil {
		return s.unknown(codeWriteFailed)
	}
	return s.done()
}

// How long the one withdrawal of a lost writer may take.
const withdrawalLimit = 10 * time.Second
