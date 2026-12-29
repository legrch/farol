package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// ReadQuery reads one connector process's output window.
type ReadQuery struct {
	OperationID string
	Request     OutputCommand
}

// ReadResult is one output window.
type ReadResult struct{ Response *OutputResult }

// Read observes the original attempt through a fresh READ lease, or the
// stored original result when this root holds no record of the operation.
func (on Slotted) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	c := on.c
	if !c.valid(query.OperationID) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	leased, err := on.Lease(ctx, LeaseQuery{})
	if err != nil {
		return nil, err
	}
	operation := query.OperationID
	var retained *Attempt
	var service *Service
	var workspace ObservationWorkspace
	var kept *released
	var facts TerminalResult
	stored := false
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt, exists := original(held, operation)
		switch {
		case !exists:
			stored = true
		case attempt == nil:
			err = refuse("PROCESS_HANDLE_MISMATCH")
		case held.Entry(operation).Phase == ledger.Pending || attempt.cancelUnknown || attempt.collectionErr != nil:
			err = uncertain()
		default:
			retained, service, workspace = attempt, attempt.service, attempt.workspace
			if kept = attempt.released; kept != nil {
				facts = *attempt.result
			}
		}
	})
	if stored {
		return c.Cold(ctx, ColdQuery{Lease: leased.Lease, OperationID: operation, Request: query.Request})
	}
	if err != nil {
		return nil, err
	}
	if kept != nil {
		return c.stored(ctx, leased.Lease, operation, retained, *kept, facts, workspace, query.Request)
	}
	if service == nil || workspace == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	observer, err := newConnectorObserver(service, &guard{ReadLease: leased.Lease, c: c, operation: operation, original: retained}, workspace)
	if err != nil {
		return nil, engine(err)
	}
	return observed(observer.Read(ctx, query.Request))
}

// Window is the read output window; an absent result has none.
func (r *ReadResult) Window() *OutputResult {
	if r == nil {
		return nil
	}
	return r.Response
}
