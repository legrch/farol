package write

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Find is the operation as one look at the ledger answers it for the target.
func (c *Capability) Find(params capabilityport.WriteFindParams) (capabilityport.FoundWrite, error) {
	operation := params.Operation
	workspace := params.Workspace
	path := params.Path
	caller := params.Caller

	view := c.view()
	if view == nil || !caller.Valid() {
		return nil, mutation.InvalidRequest()
	}
	out := &found{
		ledger:    view,
		operation: operation,
	}
	var refused error
	view.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		record := held.Attempt(operation)
		out.missing = record == nil
		if record == nil {
			return
		}
		out.original = record.Value
		entry := held.Entry(operation)
		switch {
		case entry.Earlier && (!entry.Rested || held.Failure(operation) == nil):
			// A repeat can belong to a different client. The journal holds the original.
			out.earlier = true
		case entry.Client.Valid() && entry.Client != caller:
			refused = mutation.Bounded("COMPUTER_MUTATION_OPERATION_NOT_FOUND", "operation-store")
		case entry.Rested:
			// Refused before the engine: the journal has nothing of it.
			out.failure = held.Failure(operation)
		case record.Value == nil || record.Value.workspace != workspace || record.Value.path != path:
			refused = mutation.Bounded("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
		case entry.Phase == ledger.Pending:
			refused = mutation.Bounded("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
		default:
			out.engine, out.failure = record.Value.engine, held.Failure(operation)
		}
	})
	if refused != nil {
		return nil, refused
	}
	return out, nil
}

// found is one look: what the ledger held then, and the ledger it was.
type found struct {
	ledger    repoport.Ledger[*Attempt]
	operation string
	original  *Attempt
	missing   bool
	earlier   bool
	engine    capabilityport.MutationAttempt
	failure   error
}

func (f *found) Missing() bool                          { return f.missing }
func (f *found) Earlier() bool                          { return f.earlier }
func (f *found) Engine() capabilityport.MutationAttempt { return f.engine }
func (f *found) Failure() error                         { return f.failure }

// Appeared reports that the ledger holds an attempt of the operation now.
func (f *found) Appeared() bool {
	appeared := false
	f.ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) { appeared = held.Attempt(f.operation) != nil })
	return appeared
}

// Settle settles the record only while it holds the attempt that was looked at.
func (f *found) Settle() {
	if f.original == nil {
		return
	}
	f.ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		if record := held.Attempt(f.operation); record != nil && record.Value == f.original {
			held.Settle(repoport.SettleParams{
				ID:      f.operation,
				Settled: true,
			})
		}
	})
}
