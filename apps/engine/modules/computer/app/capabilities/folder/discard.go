package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// DiscardCommand ends the pending pick before the desktop opens its picker.
type DiscardCommand struct{}

// DiscardResult is its answer.
type DiscardResult struct {
	connector.Outcome
}

// Discard refuses over a closed desktop, and then nothing changes.
func (s *Capability) Discard(context.Context, DiscardCommand) (*DiscardResult, error) {
	if s.deps.Desktop.LaunchFacts().Closed {
		return &DiscardResult{connector.Declined(folder.CodeAuthority)}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.picked = nil
	return &DiscardResult{connector.Succeeded()}, nil
}
