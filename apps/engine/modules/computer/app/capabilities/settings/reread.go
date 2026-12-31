package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Reread is the document as the file holds it now, read anew, nil where the file
// could not be read. It settles what a write of unknown outcome left in the file,
// and writes and publishes nothing.
func (s *Capability) Reread(context.Context) *document.Object {
	s.turn.lock()
	defer s.turn.unlock()
	if s.lost() || !s.again() {
		return nil
	}
	s.mu.lock()
	defer s.mu.unlock()
	return s.shown().Document
}
