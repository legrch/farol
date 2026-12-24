package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
)

// Reservation is the owner of the authority as the connector key change asks
// for it, and a folder command whose caller holds nothing. Composition sets it
// before the core serves; without an owner everything is refused.
type Reservation struct{ Authority *service.Service }

var _ capability.KeyReservation = Reservation{}

// ReserveKeyChange takes the reservation and the connector's slot.
func (r Reservation) ReserveKeyChange(ctx context.Context) (func(), capability.Recorded) {
	refused := capability.Recorded{Status: capability.RecordRefused, Code: codeTransition}
	if r.Authority == nil {
		return nil, refused
	}
	result, err := r.Authority.Reserve(ctx, service.ReserveCommand{})
	if err != nil {
		// Nothing was asked of the key or the settings.
		return nil, refused
	}
	return result.Release, capability.Recorded{Status: result.Status, Code: result.Code, Document: result.Document}
}

// HoldSettled takes the reservation and the connector's slot, as a change of
// the key does, and answers no document. False where a change, a start, an
// unfinished original stop, a Quit or an update holds them.
func (r Reservation) HoldSettled(ctx context.Context) (func(), bool) {
	release, _ := r.ReserveKeyChange(ctx)
	return release, release != nil
}

// HoldPublication takes the reservation for a publication the desktop asked for,
// or answers the code of what refuses it.
func (r Reservation) HoldPublication(ctx context.Context) (func(), string) {
	if r.Authority == nil {
		return nil, codeTransition
	}
	result, err := r.Authority.ReservePublication(ctx, service.ReservePublicationCommand{})
	if err != nil {
		return nil, codeTransition
	}
	return result.Release, result.Code
}

// HoldChange takes the reservation for one change that its own owner makes and
// stops nothing. False where another holds it.
func (r Reservation) HoldChange(ctx context.Context) (func(), bool) {
	if r.Authority == nil {
		return nil, false
	}
	held, err := r.Authority.Hold(ctx, service.HoldCommand{Holder: service.AuthorityChange})
	if err != nil || held.Release == nil {
		return nil, false
	}
	return func() { held.Release(service.Released{}) }, true
}
