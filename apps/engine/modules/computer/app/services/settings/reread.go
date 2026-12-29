package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// RereadQuery asks for the document as the file holds it now, read anew.
type RereadQuery struct{}

// RereadResult is that document, nil where the file could not be read.
type RereadResult struct{ Document *document.Object }

// Reread settles what a write of unknown outcome left in the file. It writes
// and publishes nothing.
func (s *Service) Reread(context.Context, RereadQuery) (*RereadResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if s.lost() || !s.again() {
		return &RereadResult{}, nil
	}
	s.mu.lock()
	defer s.mu.unlock()
	return &RereadResult{s.shown().Document}, nil
}
