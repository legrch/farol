package settings

import (
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
)

// PendingToWire maps a retained publication to its wire shape; nil stays nil.
func PendingToWire(p *delivery.Pending) *wire.SettingsStorePending {
	if p == nil {
		return nil
	}
	return &wire.SettingsStorePending{Backend: p.Backend, OperationId: p.OperationID, ProfileId: p.ProfileID, WorkspaceId: p.WorkspaceID, RelativePath: p.RelativePath, ComputerGeneration: strconv.FormatUint(p.ComputerGeneration, 10), BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt}
}

// pendingFromWire reads a caller's copy of a retained publication; the delivery
// service judges its values.
func pendingFromWire(p wire.SettingsStorePending) (delivery.Pending, error) {
	generation, err := strconv.ParseUint(p.ComputerGeneration, 10, 64)
	if err != nil {
		return delivery.Pending{}, delivery.ErrInvalid
	}
	return delivery.Pending{Backend: p.Backend, OperationID: p.OperationId, ProfileID: p.ProfileId, WorkspaceID: p.WorkspaceId, RelativePath: p.RelativePath, ComputerGeneration: generation, BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt}, nil
}
