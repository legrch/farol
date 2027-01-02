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
	defer s.enter(context.WithoutCancel(ctx))()
	if err := s.fence(ctx); err != nil {
		return s.unknown(codeWriteFailed)
	}
	return s.done()
}

// Every loss, including one reported by the writer itself, ends the grant
// before the file fence or a withdrawal can wait.
func (s *Capability) lose() {
	s.deps.Claude.Retire()
	s.fenceDocument()
}

// How long the one withdrawal of a lost writer may take.
const withdrawalLimit = 10 * time.Second
