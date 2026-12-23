package authority

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/modules/computer/app/services/authority"
)

// Reservation is the owner of the authority as the connector key change asks
// for it.
type Reservation struct{ Authority *service.Service }

var _ capability.KeyReservation = Reservation{}

// ReserveKeyChange takes the reservation and the connector's slot.
func (r Reservation) ReserveKeyChange(ctx context.Context) (func(), capability.Recorded) {
	result, err := r.Authority.Reserve(ctx, service.ReserveCommand{})
	if err != nil {
		// Nothing was asked of the key or the settings.
		return nil, capability.Recorded{Status: capability.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}
	}
	return result.Release, capability.Recorded{Status: result.Status, Code: result.Code, Document: result.Document}
}
