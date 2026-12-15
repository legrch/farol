package boot

import (
	"context"
	"encoding/json"
	ledgerdomain "github.com/legrch/farol/modules/computer/domain/ledger"
	"strconv"
	"sync"

	"github.com/legrch/farol/modules/computer/app/port"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	"github.com/legrch/farol/modules/computer/domain/authority"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
)

// The engine may have admitted or completed an effect before an error reaches
// composition (for example, final disclosure after authority expires). Only its
// retained result can settle that attempt; a typed policy error alone cannot.
type connectorMutationUnsettled struct{ cause error }

func (e *connectorMutationUnsettled) Error() string { return "connector_mutation_unsettled" }
func (e *connectorMutationUnsettled) Unwrap() error { return e.cause }

func connectorMutationTarget(op mutationct.Operation) (string, state.Kind) {
	switch v := op.(type) {
	case mutationct.Write:
		return v.RelativePath, state.WriteKind
	case mutationct.Edit:
		return v.RelativePath, state.EditKind
	case mutationct.Remove:
		return v.RelativePath, state.RemoveKind
	default:
		return "", ""
	}
}

// Trusted composition selects slot and the existing shared mutation owner.
// External routing is a separate gate; this join opens no storage or endpoint.
func (s *computerConnector) mutate(ctx context.Context, slot *connectorSlot, operation, call string, request mutationct.ConnectorRequest) (*mutationct.ConnectorResponse, error) {
	return s.mutateForSelfTest(ctx, slot, operation, call, request, nil, nil)
}

func (s *computerConnector) mutateForSelfTest(ctx context.Context, slot *connectorSlot, operation, call string, request mutationct.ConnectorRequest, run *selfTestRunLease, bounded *selfTestBoundWorkspace) (*mutationct.ConnectorResponse, error) {
	if s == nil || s.mutations == nil || s.mutations.computer != s.root || slot == nil || slot.Attachment().route == nil || slot.Attachment().route.issuer == nil || slot.Attachment().guard == nil || slot.Attachment().guard.root != s.root ||
		ctx == nil || ctx.Err() != nil || !desktop.ValidID(operation) || !desktop.ValidID(call) {
		return nil, mutationInvalid()
	}
	request.Operation = mutationInputCopy(request.Operation)
	if err := mutationct.ValidateConnectorRequest(request); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(request)
	if err != nil || len(raw) > 512*1024 {
		return nil, mutationInvalid()
	}
	path, kind := connectorMutationTarget(request.Operation)
	var native port.MutableWorkspace = s.mutations.dependencies.native
	if run != nil {
		if bounded == nil || bounded.native == nil || !bounded.binding.Valid() || bounded.binding.Creation.Identity.OperationID != run.operation || bounded.binding.Creation.WorkspaceID != run.workspace || request.WorkspaceID != run.workspace || path != state.ScratchPath(run.operation)+"/check.txt" || !validSelfTestFileOperation(request.Operation) {
			return nil, mutationInvalid()
		}
		native = bounded
	} else if bounded != nil {
		return nil, mutationInvalid()
	}
	generation, err := strconv.ParseUint(slot.Publication().Generation, 10, 64)
	if err != nil || generation > state.MaxSafeInteger {
		return nil, mutationInvalid()
	}
	callGeneration, err := strconv.ParseUint(slot.Execution().Generation, 10, 64)
	if err != nil || callGeneration > state.MaxSafeInteger {
		return nil, mutationInvalid()
	}
	ledger := s.mutations
	held := ledger.lockLedger()
	runOwnsAdmission := run != nil && ledger.selfTestRun == run && run.ledger == ledger && run.active && run.ctx.Err() == nil && !run.cleanupStarted && !ledger.stagePending && !ledger.stageClosed && ledger.scratchPreflight == nil && bounded.binding.Creation.ComputerGeneration == generation
	if (run != nil && !runOwnsAdmission) || (held.ScratchPending() && !runOwnsAdmission) {
		held.Leave()
		return nil, &mutationct.Failure{Code: "COMPUTER_MUTATION_IN_PROGRESS", Source: "operation-store", Retry: "never"}
	}
	// Kept until mutation-history retention (doc 39) bounds the on-disk inventory.
	if held.State().Frozen || held.State().Reserved || held.Record(operation) != nil || ledgerdomain.Full(held.Len()) {
		held.Leave()
		return nil, &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
	}
	record := &settingsMutationOperation{workspace: request.WorkspaceID, path: path, generation: generation, pending: true, connectorScope: true, selfTestRun: run}
	held.Insert(operation, record)
	held.Leave()
	finish := func(service *mutationsvc.ConnectorService, err error, settled bool) {
		held := ledger.lockLedger()
		record.connector, record.failure, record.settled, record.pending = service, err, settled, false
		held.Leave()
	}
	if err := s.root.claim(operation); err != nil {
		finish(nil, err, true)
		return nil, err
	}
	lease, err := slot.Attachment().route.admit(ctx, authority.Write)
	if err != nil {
		finish(nil, err, true)
		return nil, err
	}
	b, h := lease.Binding(), slot.Host()
	selected := mutationsvc.ConnectorSelection{ConnectorOwner: mutationsvc.ConnectorOwner{OperationID: operation, OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID},
		ComputerGeneration: generation, Origin: state.ConnectorOrigin{BuildID: h.BuildID, BackendGeneration: h.BackendGeneration, RuntimeID: h.RuntimeID, ConnectorGeneration: h.ConnectorGeneration,
			SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, CallID: call, Generation: callGeneration, Operation: kind}}
	service, err := mutationsvc.NewForConnectorExecution(selected, lease, ledger.dependencies.repository, native, ledger.dependencies.digester, &sync.Mutex{}, s.clock)
	if err != nil {
		finish(nil, err, true)
		return nil, err
	}
	contract := mutationct.NewConnectorExecution(service)
	if err := contract.Check(ctx, request); err != nil {
		// No mutation intent, journal write or native execution has been entered.
		// Keep the one-shot refusal without blocking ordinary clean retirement.
		finish(nil, err, true)
		return nil, err
	}
	result, err := contract.Execute(ctx, request)
	finish(service, err, settledConnectorMutation(result, err))
	if err != nil {
		return nil, &connectorMutationUnsettled{cause: err}
	}
	return result, err
}

func settledConnectorMutation(result *mutationct.ConnectorResponse, err error) bool {
	return err == nil && result != nil && result.Publication == "durable" && (result.Phase == "completed" || result.Phase == "failed")
}

func (s *computerConnector) observeMutation(ctx context.Context, slot *connectorSlot, operation string, request mutationct.ConnectorObservation) (*mutationct.ConnectorResponse, error) {
	if s == nil || s.mutations == nil || s.mutations.computer != s.root || ctx == nil || ctx.Err() != nil || !desktop.ValidID(operation) || !desktop.ValidID(request.WorkspaceID) || !state.RelativePath(request.RelativePath) {
		return nil, mutationInvalid()
	}
	guard, err := s.mutationObservation(ctx, slot)
	if err != nil {
		return nil, err
	}
	owner := mutationsvc.ConnectorOwner{OperationID: operation, OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}
	identity := state.Identity{Scope: state.ScopeConnector, OperationID: operation, OwnerID: owner.OwnerID, ProfileID: owner.ProfileID, ComputerID: owner.ComputerID}
	// Even an in-memory refusal is observed only under current read authority.
	if err := guard.WithMutationObservation(ctx, identity, request.WorkspaceID, request.RelativePath, func() error { return nil }); err != nil {
		return nil, err
	}
	ledger := s.mutations
	// The append-only ledger can gain an attempt while a cold Load is outside
	// all gates. Reconcile under current read authority before disclosure. At
	// most one cold read and one retained observation occur; no lease is renewed.
	for observation := 0; observation < 2; observation++ {
		held := ledger.lockLedger()
		record := held.Record(operation)
		var service *mutationsvc.ConnectorService
		if record != nil {
			if !record.connectorScope || record.process != nil || record.workspace != request.WorkspaceID || record.path != request.RelativePath {
				held.Leave()
				return nil, &mutationct.Failure{Code: "COMPUTER_MUTATION_OPERATION_CONFLICT", Source: "operation-store", Retry: "never"}
			}
			if record.pending {
				held.Leave()
				return nil, &mutationct.Failure{Code: "COMPUTER_MUTATION_IN_PROGRESS", Source: "operation-store", Retry: "never"}
			}
			service, err = record.connector, record.failure
		}
		held.Leave()
		var observer *mutationsvc.ConnectorObserver
		if record != nil {
			if service == nil {
				if err == nil {
					return nil, mutationInvalid()
				}
				return nil, err
			}
			observer, err = service.Observer(guard)
		} else {
			observer, err = mutationsvc.NewConnectorObserver(owner, ledger.dependencies.repository, guard)
		}
		if err != nil {
			return nil, err
		}
		result, err := mutationct.NewConnectorObservation(observer).Observe(ctx, request)
		if record == nil {
			appeared := false
			checkErr := guard.WithMutationObservation(ctx, identity, request.WorkspaceID, request.RelativePath, func() error {
				held := ledger.lockLedger()
				appeared = held.Record(operation) != nil
				held.Leave()
				return nil
			})
			if checkErr != nil {
				return nil, checkErr
			}
			if appeared {
				continue // Inspect the original retained owner outside both gates.
			}
		} else if settledConnectorMutation(result, err) {
			held = ledger.lockLedger()
			record.settled = true
			held.Leave()
		}
		return result, err
	}
	return nil, &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
}
