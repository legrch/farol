package settings

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// Record makes one change that a neighbour names, and answers it as the
// neighbour keeps it.
func (s *Capability) Record(ctx context.Context, change request.Change) connector.Recorded {
	return s.Change(ctx, change).recorded()
}
