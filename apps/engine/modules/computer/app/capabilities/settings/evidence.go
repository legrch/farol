package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Shown is the document as it now stands, or why there is none, as the support
// report reads it.
func (s *Capability) Shown(ctx context.Context) (*document.Object, string, error) {
	shown := s.Snapshot(ctx)
	return shown.Document, shown.Error, nil
}
