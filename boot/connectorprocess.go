package boot

import (
	"context"
	"sync"

	"github.com/legrch/farol/modules/computer/app/port"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// The shell request and selection names stay for the self-test paths.
type connectorShellRequest = port.ShellInput       // temporary until P9
type connectorShellSelection = port.ShellSelection // temporary until P9

// connectorSlotPort is one live connector slot of this root as the
// connector operations use it. It is comparable: two values are the same
// connector incarnation exactly when they are equal.
type connectorSlotPort struct {
	slot *connectorSlot
	s    *computerConnector
}

func (s *computerConnector) processSlot(slot *connectorSlot) port.Slot {
	return connectorSlotPort{slot: slot, s: s}
}

func (p connectorSlotPort) Host() port.ConnectorHost                 { return p.slot.Host() }
func (p connectorSlotPort) Publication() connectordomain.Publication { return p.slot.Publication() }
func (p connectorSlotPort) Execution() connectordomain.Execution     { return p.slot.Execution() }
func (p connectorSlotPort) Binding() connectordomain.Binding         { return p.slot.Binding() }
func (p connectorSlotPort) Sealed() authority.Approval               { return p.slot.Attachment().route.sealed }
func (p connectorSlotPort) Routed() bool {
	return p.slot != nil && p.s != nil && p.s.root != nil && p.slot.Attachment().route != nil && p.slot.Attachment().route.issuer != nil
}
func (p connectorSlotPort) Ready() bool {
	return p.slot != nil && p.s != nil && p.s.root != nil && p.s.mutations != nil && p.s.mutations.computer == p.s.root &&
		p.slot.Attachment().guard != nil && p.slot.Attachment().guard.root == p.s.root && p.slot.Attachment().route != nil && p.slot.Attachment().route.issuer != nil
}
func (p connectorSlotPort) Admit(ctx context.Context, kind authority.Capability) (port.Execution, error) {
	lease, err := p.slot.Attachment().route.admit(ctx, kind)
	if err != nil {
		return nil, err
	}
	return lease, nil
}
func (p connectorSlotPort) Current(ctx context.Context, inspect func(bool) error) error {
	return p.slot.Attachment().guard.WithConnectorCurrent(ctx, p.slot.Host(), inspect)
}

// processConnector is the connector process operations over the root's
// current state.
func (s *computerConnector) processConnector() *processsvc.Connector {
	return processsvc.NewConnector(s.processDependencies())
}

// processDependencies reads the root's current state. Without a ledger the
// operations refuse, and a drain has nothing to do.
func (s *computerConnector) processDependencies() processsvc.ConnectorDependencies {
	if s == nil || s.root == nil || s.mutations == nil {
		return processsvc.ConnectorDependencies{Valid: desktop.ValidID}
	}
	view, err := operationsvc.NewView(s.mutations.ledger, operationsvc.Access[*settingsMutationOperation, *processsvc.Attempt]{
		Attempt: func(r *settingsMutationOperation) *processsvc.Attempt { return r.process },
		New: func(p *processsvc.Attempt, run *port.RunToken) *settingsMutationOperation {
			return &settingsMutationOperation{generation: p.Generation(), pending: true, connectorScope: true, run: run, process: p}
		},
		Owner: recordOwner, Failure: recordFailure, Fail: failRecord, Settle: settleRecord, Claim: s.root.claim})
	if err != nil {
		return processsvc.ConnectorDependencies{Valid: desktop.ValidID}
	}
	repository := s.mutations.dependencies.repository
	reservations, _ := repository.(processsvc.Reservations)
	results, _ := repository.(processsvc.StoredResults)
	publisher, _ := repository.(processsvc.Publisher)
	return processsvc.ConnectorDependencies{Ledger: view, Claim: s.root.claim,
		OwnerID: s.root.ownerID, ComputerID: s.root.computerID, ProfileID: s.root.peer.ProfileId,
		Reservations: reservations, Results: results, Publisher: publisher, Observe: nativeProcessObservation,
		Clock: s.clock, Timers: systemclock.System{}, Gate: func() processsvc.Gate { return &sync.Mutex{} },
		Lifetime: s.lifetime, Filter: s.auditFilter, Slots: s.auditSlots, Valid: desktop.ValidID, Retirement: processRetirement}
}

// The ledger record accessors every connector attempt kind shares.
func recordOwner(r *settingsMutationOperation) *port.RunToken { return r.run }
func recordFailure(r *settingsMutationOperation) error        { return r.failure }
func failRecord(r *settingsMutationOperation, err error)      { r.failure = err }
func settleRecord(r *settingsMutationOperation, settled bool) { r.settled = settled }

func nativeProcessObservation(seal processsvc.Seal) (processsvc.ObservationWorkspace, error) {
	return processinfra.NewObservationWorkspace(processsvc.ObservedWorkspace{
		WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
}

// processRun is the self-test run of one shell start; temporary until P9.
func (s *computerConnector) processRun(run *selfTestRunLease) *processsvc.Run {
	if run == nil {
		return nil
	}
	return &processsvc.Run{Workspace: run.Workspace(), Owner: run.Owner(), Owns: func() bool { return s.runOwnsAdmission(run) }}
}

// shellSelection answers a producer's contract refusals in process terms.
func shellSelection(selectLaunch connectorShellSelection) port.ShellSelection {
	if selectLaunch == nil {
		return nil
	}
	return func(ctx context.Context, lease port.Execution, in port.ShellInput) (port.Prepared, port.ObservationWorkspace, error) {
		prepared, workspace, err := selectLaunch(ctx, lease, in)
		return prepared, workspace, processct.ServiceFailure(err)
	}
}

func (s *computerConnector) processMethods(slot *connectorSlot, selectLaunch connectorShellSelection) map[string]desktop.Method {
	if selectLaunch == nil || s.mutations == nil {
		return nil
	}
	return connectordesktop.Process{Connector: s.processConnector, Slot: s.processSlot(slot), Select: shellSelection(selectLaunch),
		Check: func(ctx context.Context, current connectordomain.Execution) error {
			return s.checkMutationSlot(ctx, slot, current)
		}}.Methods()
}
