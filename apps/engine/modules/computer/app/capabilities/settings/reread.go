package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Reread reads the file again for a write whose outcome is unknown. What the
// read makes publishable is published first. Where that is refused or fails, the
// owner keeps what it then is.
func (s *Capability) Reread(ctx context.Context) *document.Object {
	s.Restore(ctx)
	return s.readFile(ctx)
}

// readFile is the document as the file holds it now, read anew, nil where the file
// could not be read. It settles what a write of unknown outcome left in the file,
// and writes and publishes nothing.
func (s *Capability) readFile(context.Context) *document.Object {
	s.turn.Lock()
	defer s.turn.Unlock()
	if s.lost() || !s.again() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shown().Document
}

// again also settles an unread save on the next ordinary turn. The owner
// adopts the file before publishing its choices under the Store gate.
func (s *Capability) again() bool {
	if !s.reloadDocument() {
		return false
	}
	s.refreshClaude(context.Background())
	return true
}
