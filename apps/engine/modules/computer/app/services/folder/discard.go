package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// DiscardCommand ends the pending pick before the desktop opens its picker.
type DiscardCommand struct{ Facts Facts }

// DiscardResult is its answer.
type DiscardResult struct{ Outcome }

// Discard refuses over a closed desktop, and then nothing changes.
func (s *Service) Discard(_ context.Context, command DiscardCommand) (*DiscardResult, error) {
	if command.Facts.Closed {
		return &DiscardResult{refused(rules.CodeAuthority)}, nil
	}
	s.mu.lock()
	defer s.mu.unlock()
	s.picked = nil
	return &DiscardResult{done()}, nil
}
