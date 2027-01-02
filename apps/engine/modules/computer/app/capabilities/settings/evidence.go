package settings

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// Shown is the document as it now stands, or why there is none, as the support
// report reads it.
func (s *Capability) Shown(ctx context.Context) (*peerport.ShownResult, error) {
	shown := s.Snapshot(ctx)
	return &peerport.ShownResult{
		Document: shown.Document,
		Code:     shown.Error,
	}, nil
}
