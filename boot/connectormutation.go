package boot

import (
	"context"
	"github.com/legrch/farol/modules/computer/app/port"
	"sync"

	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	"github.com/legrch/farol/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

// mutationConnector is the connector mutation operations over the root's
// current state.
func (s *computerConnector) mutationConnector() *mutationsvc.Connector {
	return mutationsvc.NewConnector(s.mutationDependencies())
}

// mutationDependencies reads the root's current state. Without this root's
// ledger the operations refuse.
func (s *computerConnector) mutationDependencies() mutationsvc.ConnectorDependencies {
	d := mutationsvc.ConnectorDependencies{Valid: desktop.ValidID, Unavailable: workspacect.StoreUnavailable}
	if s == nil || s.root == nil {
		return d
	}
	d.OwnerID, d.ComputerID, d.ProfileID, d.Clock = s.root.ownerID, s.root.computerID, s.root.peer.ProfileId, s.clock
	if s.mutations == nil || s.mutations.computer != s.root {
		return d
	}
	view, err := operationsvc.NewView(s.mutations.ledger, operationsvc.Access[*settingsMutationOperation, *mutationsvc.Attempt]{
		Attempt: func(r *settingsMutationOperation) *mutationsvc.Attempt { return r.mutation },
		New: func(a *mutationsvc.Attempt, run *port.RunToken) *settingsMutationOperation {
			return &settingsMutationOperation{workspace: a.Workspace(), path: a.Path(), generation: a.Generation(), pending: true, connectorScope: true, run: run, mutation: a}
		},
		Owner: recordOwner, Failure: recordFailure, Fail: failRecord, Settle: settleRecord, Claim: s.root.claim})
	if err != nil {
		return d
	}
	d.Ledger, d.Gate = view, func() mutationsvc.Gate { return &sync.Mutex{} }
	d.Repository, d.Native, d.Digester = s.mutations.dependencies.repository, s.mutations.dependencies.native, s.mutations.dependencies.digester
	return d
}

// A current request selects neither an owner nor a write lease. The socket's
// previously selected slot must still be the exact live connector incarnation;
// the session service compares it under its admission and releases it before
// repository or native IO. The original execution/read lease rechecks authority
// at the existing effect/disclosure gates.
func (s *computerConnector) checkMutationSlot(ctx context.Context, slot *connectorSlot, current connectordomain.Execution) error {
	var named session.SlotHandle // stays nil for a nil slot; a typed nil is not nil
	if slot != nil {
		named = slot
	}
	_, err := s.session.ConfirmMutationSlot(ctx, session.ConfirmMutationSlotQuery{Slot: named, Execution: current})
	return err
}
