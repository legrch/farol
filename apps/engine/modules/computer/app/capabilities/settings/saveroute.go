package settings

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// SaveRoute saves the Task route over the revision its owner approved, as Route
// does, and answers it as its owner is told.
func (s *Capability) SaveRoute(ctx context.Context, route *document.Object, revision uint64, now string) connector.Recorded {
	return s.Route(ctx, route, &revision, now).recorded()
}
