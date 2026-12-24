package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	authority "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
)

// Reservation is the owner of the authority as a start asks for it.
type Reservation struct{ Authority *authority.Service }

var _ capability.StartReservation = Reservation{}

// HoldStart takes the reservation for a connector start.
func (r Reservation) HoldStart(ctx context.Context) (func(), bool) {
	result, err := r.Authority.Hold(ctx, authority.HoldCommand{Holder: authority.ConnectorStart})
	if err != nil || result.Release == nil {
		return nil, false
	}
	// A start leaves nothing behind that the owner has to record.
	return func() { result.Release(authority.Released{}) }, true
}

// Held reports that somebody holds it now; an owner that cannot say is held.
func (r Reservation) Held(ctx context.Context) bool {
	result, err := r.Authority.Taken(ctx, authority.TakenQuery{})
	return err != nil || result.Taken
}
