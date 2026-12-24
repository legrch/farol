package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ObserveQuery reads one connector mutation's result through the live slot.
type ObserveQuery struct {
	Slot        capability.Slot
	OperationID string
	Request     ConnectorObservation
}

// ObserveResult is the attempt's retained or stored result.
type ObserveResult struct{ Response *ConnectorResult }

// Answer is the retained result; present is false for an absent result.
func (r *ObserveResult) Answer() (result *ConnectorResult, present bool) {
	if r == nil {
		return nil, false
	}
	return r.Response, true
}

// Observe discloses the original attempt's retained result, or the stored
// result when this root holds no record of it, only under current read
// authority. The append-only ledger can gain an attempt while a cold load is
// outside all gates, so it is reconciled under that authority before
// disclosure. At most one cold read and one retained observation occur; no
// lease is renewed.
func (c *Connector) Observe(ctx context.Context, query ObserveQuery) (*ObserveResult, error) {
	request, operation := query.Request, query.OperationID
	if !c.ready() || ctx == nil || ctx.Err() != nil || !c.d.Valid(operation) || !c.d.Valid(request.WorkspaceID) || !state.RelativePath(request.RelativePath) {
		return nil, invalidRequest()
	}
	observed, err := c.Observation(ctx, ObservationQuery{Slot: query.Slot})
	if err != nil {
		return nil, err
	}
	guard := observed.Observation
	owner := ConnectorOwner{OperationID: operation, OwnerID: c.d.OwnerID, ProfileID: c.d.ProfileID, ComputerID: c.d.ComputerID}
	identity := owner.identity()
	// Even an in-memory refusal is observed only under current read authority.
	if err := guard.WithMutationObservation(ctx, identity, request.WorkspaceID, request.RelativePath, func() error { return nil }); err != nil {
		return nil, err
	}
	for observation := 0; observation < 2; observation++ {
		var original *Attempt
		var service *ConnectorService
		exists, repeat := false, false
		var refused error
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			original, exists = held.Attempt(operation)
			switch {
			case !exists:
			case held.Entry(operation).Rested && held.Failure(operation) != nil:
				// Refused before the engine: the journal has nothing of it.
				err = held.Failure(operation)
			case held.Entry(operation).Earlier:
				// The journal's record answers, as for a cold owner.
				repeat = true
			case original == nil || original.workspace != request.WorkspaceID || original.path != request.RelativePath:
				refused = bounded("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
			case held.Entry(operation).Phase == ledger.Pending:
				refused = bounded("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
			default:
				service, err = original.service, held.Failure(operation)
			}
		})
		if refused != nil {
			return nil, refused
		}
		var observer *ConnectorObserver
		switch {
		case repeat:
			observer, err = NewConnectorObserver(owner, c.d.Repository, guard)
		case exists && service == nil && err == nil:
			return nil, invalidRequest()
		case exists && service == nil:
			return nil, err
		case exists:
			observer, err = service.Observer(guard)
		default:
			observer, err = NewConnectorObserver(owner, c.d.Repository, guard)
		}
		if err != nil {
			return nil, err
		}
		out, err := observer.Observe(ctx, request)
		if err != nil {
			out, err = nil, &Boundary{Err: err}
		} else if out == nil {
			err = &Boundary{}
		}
		if !exists {
			appeared := false
			checkErr := guard.WithMutationObservation(ctx, identity, request.WorkspaceID, request.RelativePath, func() error {
				c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) { _, appeared = held.Attempt(operation) })
				return nil
			})
			if checkErr != nil {
				return nil, checkErr
			}
			if appeared {
				continue // Inspect the original retained owner outside both gates.
			}
		} else if original != nil && settled(out, err) {
			c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
				if current, _ := held.Attempt(operation); current == original {
					held.Settle(operation, true)
				}
			})
		}
		if err != nil {
			return nil, err
		}
		return &ObserveResult{Response: out}, nil
	}
	return nil, outcomeUnknown()
}
