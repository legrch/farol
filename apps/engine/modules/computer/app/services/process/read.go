package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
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

// cold looks up a stored result. It belongs only to an already admitted
// qualified root lifetime whose original operation is absent. No disk result
// can clear a retained owner, claim a new operation, renew its execution,
// settle retirement, or reconstruct a child. The fixed original seal selects
// the physical workspace; a request supplies no roots or callbacks.
func (c *Service) cold(ctx context.Context, lease *readLease, query ReadQuery) (*ReadResult, error) {
	if !c.ready() || lease == nil || ctx == nil || c.d.Observe == nil ||
		!c.valid(query.OperationID) || !c.valid(query.Handle) || !query.Window.Valid(true) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	operation := query.OperationID
	current := c.guard(lease, operation, nil)
	// Gate internal journal IO by the current authenticated READ lifetime.
	// Full original-path and fresh physical authority checks follow the sealed
	// load, before any output or retained metadata may leave the root.
	if err := current.check(ctx); err != nil {
		return nil, err
	}
	scope := lease.ConnectorScope()
	identity := mutation.Identity{Scope: mutation.ScopeConnector, OperationID: operation,
		OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}
	result, err := c.d.Journal.LoadProcessTerminal(ctx, identity)
	if currentErr := current.check(ctx); currentErr != nil {
		return nil, currentErr
	}
	if err != nil {
		return nil, uncertain()
	}
	if result == nil {
		return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
	}
	if !result.Valid() || result.Intent.OperationID != operation ||
		result.Scope.OwnerID != identity.OwnerID || result.Scope.Host.ProfileID != identity.ProfileID || result.Scope.ComputerID != identity.ComputerID {
		return nil, uncertain()
	}
	if !result.Scope.BelongsTo(scope.ConnectionID) {
		return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
	}
	var workspace client.ObservationWorkspace
	if !result.Intent.Seal.Full {
		workspace, err = c.d.Observe(result.Intent.Seal)
		if err != nil || workspace == nil {
			return nil, refuse("PROCESS_UNAVAILABLE")
		}
	}
	reader, err := c.d.Engine.Retained(*result, result.State(), current, workspace)
	if err != nil {
		return nil, err
	}
	return observed(reader.Read(ctx, query.Handle, query.Window))
}

// observed maps one engine read to its answer. Facts that do not
// allow the state they are answered with are an unknown outcome.
func observed(out *processdomain.Reading, err error) (*ReadResult, error) {
	if err != nil {
		return nil, processdomain.Refused(err)
	}
	if out == nil {
		return nil, &processdomain.Failure{Code: "PROCESS_OBSERVATION_UNKNOWN", Unknown: true}
	}
	if !out.Observation.Consistent(out.State) {
		return nil, uncertain()
	}
	return &ReadResult{Reading: out}, nil
}
