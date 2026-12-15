package continuity

import (
	"context"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	continuitysvc "github.com/legrch/farol/modules/computer/app/services/continuity"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// status is the diagnostic read of the protected WAL. It carries no operation
// identity; matching historical bytes never constitutes current authority.
func (a *Adapter) status() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerContinuityStatusRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		status, err := a.owner.Status(ctx)
		if errors.Is(err, continuitysvc.ErrUnavailable) {
			return nil, workspacect.StoreUnavailable()
		}
		if err != nil {
			return desktop.Result(nil, err)
		}
		return desktop.Result(&wire.ComputerContinuityStatusResponse{
			Present: status.Present, Restricted: status.Restricted,
			CurrentQualified: status.CurrentQualified, EntryCount: status.EntryCount,
			Delivery:           status.Delivery,
			PendingOperationId: status.PendingOperationID, PendingPhase: status.PendingPhase,
		}, nil)
	}}
}
