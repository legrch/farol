package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ReadQuery reads one connector process's output window.
type ReadQuery struct {
	OperationID, Handle string
	Window              processdomain.Window
}

// ReadResult is one output window.
type ReadResult struct{ Reading *processdomain.Reading }

// Read observes the original attempt through a fresh READ lease, or the
// stored original result when this root holds no record of the operation.
func (on Slotted) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	c := on.c
	if !c.valid(query.OperationID) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	lease, err := on.lease(ctx)
	if err != nil {
		return nil, err
	}
	operation := query.OperationID
	var retained *Attempt
	var service capability.Process
	var workspace client.ObservationWorkspace
	var kept *released
	var facts processdomain.Completion
	stored := false
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt, exists := original(held, operation)
		switch {
		case !exists:
			stored = true
		case attempt == nil:
			err = refuse("PROCESS_HANDLE_MISMATCH")
		case attempt.execution.Origin != (processdomain.ConnectorScope{}) && !attempt.execution.Origin.BelongsTo(lease.scope.ConnectionID):
			err = refuse("PROCESS_RESULT_UNAVAILABLE")
		case held.Entry(operation).Phase == ledger.Pending || attempt.cancelUnknown || attempt.collectionErr != nil:
			err = uncertain()
		case attempt.execution.Origin == (processdomain.ConnectorScope{}):
			err = refuse("PROCESS_UNAVAILABLE")
		default:
			retained, service, workspace = attempt, attempt.service, attempt.workspace
			if kept = attempt.released; kept != nil {
				facts = *attempt.execution.Result
			}
		}
	})
	if stored {
		return c.cold(ctx, lease, query)
	}
	if err != nil {
		return nil, err
	}
	if kept != nil {
		return c.stored(ctx, lease, retained, *kept, facts, workspace, query)
	}
	if service == nil || workspace == nil && !retained.full {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	return observed(service.Read(ctx, c.guard(lease, operation, retained), workspace, query.Handle, query.Window))
}
