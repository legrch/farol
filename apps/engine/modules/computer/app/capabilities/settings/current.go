package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Current is the document the owner shows, nil where it shows none. It waits for
// no turn.
func (s *Capability) Current(ctx context.Context) *document.Object {
	return s.Snapshot(ctx).Document
}
