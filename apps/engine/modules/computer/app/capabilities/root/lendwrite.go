package root

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// LendWrite lends one write of the slot's route.
func (p *Parts[M]) LendWrite(ctx context.Context) (time.Time, func(context.Context) error, error) {
	return p.Route.Lend(ctx, authority.Write)
}
