package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// DiscardCommand ends the pending pick before the desktop opens its picker.
type DiscardCommand struct{ Facts rules.Facts }

// DiscardResult is its answer.
type DiscardResult struct{ connector.Outcome }

// Discard refuses over a closed desktop, and then nothing changes.
func (s *Capability) Discard(_ context.Context, command DiscardCommand) (*DiscardResult, error) {
	if command.Facts.Closed {
		return &DiscardResult{connector.Declined(rules.CodeAuthority)}, nil
	}
	s.mu.lock()
	defer s.mu.unlock()
	s.picked = nil
	return &DiscardResult{connector.Succeeded()}, nil
}
