package root

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// LendRead lends one read of the slot's route.
func (p *Parts[M]) LendRead(ctx context.Context) (time.Time, func(context.Context) error, error) {
	return p.Route.Lend(ctx, authority.Read)
}
