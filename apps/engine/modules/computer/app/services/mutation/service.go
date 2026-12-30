// Package mutation owns request checking and one selected mutation attempt.
// It has two roots. Service is the engine of ONE selected attempt: it checks,
// executes, publishes and observes that one mutation and nothing else, so
// the engine owns the name Service (ConnectorService is its connector
// facade). Connector is the connector mutation operations of one root
// (Mutate and Observe): it admits each attempt on the root's shared
// operation ledger and gives it its own ConnectorService.
package mutation

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type Service struct {
	lease       Execution
	owner       *ownerAuthority
	gate        Gate
	clock       port.Clock
	repository  repo.MutationRepository
	native      store.MutableWorkspace
	digester    client.MutationDigester
	operationID string
	selected    authority.Binding
	deadline    time.Time
	attempt     folder.Attempt
	cleaning    bool
	// refusedAsHeld: the journal held the operation under another binding.
	refusedAsHeld bool
}

// NewForExecution captures a trusted, already selected ordinary lease. It does
// not mint authority, select an owner by request ID, or renew an existing lease.
func NewForExecution(operationID string, lease Execution, repository repo.MutationRepository, native store.MutableWorkspace, digester client.MutationDigester, gate Gate, clock port.Clock) (*Service, error) {
	if !state.Identifier(operationID, 160) || lease == nil || repository == nil || native == nil || digester == nil || gate == nil || clock == nil {
		return nil, invalid()
	}
	b := lease.Binding()
	if !state.Identifier(b.OwnerID, 80) || !state.Identifier(b.SessionID, 160) || !state.Identifier(b.TaskID, 160) || !state.Identifier(b.ParticipantID, 160) || !state.Identifier(b.TurnID, 160) || b.TaskEpoch > state.MaxSafeInteger {
		return nil, invalid()
	}
	now := clock.Now()
	deadline := lease.Deadline()
	if now.UnixMilli() <= 0 || uint64(now.UnixMilli()) > state.MaxSafeInteger || !now.Before(deadline) || deadline.UnixMilli() <= 0 || uint64(deadline.UnixMilli()) > state.MaxSafeInteger || deadline.After(now.Add(authority.OrdinaryExecutionLifetime)) {
		return nil, authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	return &Service{operationID: operationID, lease: lease, selected: b, deadline: deadline, repository: repository, native: native, digester: digester, gate: gate, clock: clock}, nil
}
