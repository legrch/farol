package boot

import (
	"context"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatct "github.com/legrch/farol/modules/chat/contracts/admission"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	filesystem "github.com/legrch/farol/modules/computer/infra/filesystem"
	admissionpeer "github.com/legrch/farol/modules/computer/infra/peer/admission"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	taskct "github.com/legrch/farol/modules/task/contracts/admission"
	"github.com/legrch/farol/transport/desktop"
)

// ComputerRoute belongs to trusted root composition. It captures the selected
// live Task/Chat owner and native Computer owner; wire IDs select neither.
// It owns no positive admission cache and never opens, restores or repairs state.
type ComputerRoute struct {
	issuer *execution.Service
	// sealed is the issuer's own approval ceiling, kept only to explain a
	// refusal it already made; it never admits, renews or widens anything.
	sealed          authority.Approval
	workspace       computerport.Workspace
	clock           computerport.Clock
	beforeAdmission func(context.Context) error
}

// ComputerForChat takes the actual admitted handle's published facade and the
// already qualified native state owner. The immutable seal comes from its
// original admission, never decoded startup metadata or request correlation.
func ComputerForChat(store *accessrepo.Store, current *chatct.Current, seal execution.Ceiling, native *filesystem.Workspace) (*ComputerRoute, error) {
	if store == nil || current == nil || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	peer, err := admissionpeer.NewChat(current)
	if err != nil {
		return nil, computerFailure(err)
	}
	return computerRoute(store, peer, seal, native, accessrepo.Clock{})
}

// ComputerForTask selects the exact delegated task facade once, independently
// of every desktop request. Boot keeps this route for that owner's lifetime.
func ComputerForTask(store *accessrepo.Store, current *taskct.Contract, seal execution.Ceiling, native *filesystem.Workspace) (*ComputerRoute, error) {
	if store == nil || current == nil || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	peer, err := admissionpeer.NewTask(current)
	if err != nil {
		return nil, computerFailure(err)
	}
	return computerRoute(store, peer, seal, native, accessrepo.Clock{})
}

// Interfaces below are existing consumer ports, permitting explicitly labelled
// aggregate doubles. Public production constructors require concrete owners.
func computerRoute(access computerport.AccessRepository, current computerport.CurrentTaskAdmission, seal execution.Ceiling, native computerport.Workspace, clock computerport.Clock) (*ComputerRoute, error) {
	if native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	issuer, err := execution.New(access, current, clock, seal)
	if err != nil {
		return nil, computerFailure(err)
	}
	return &ComputerRoute{issuer: issuer, sealed: seal.Approval.Clone(), workspace: native, clock: clock}, nil
}

// computerUnavailable forwards to the contract failure for computerconnector.go
// alone, whose file budget leaves no room for the import; it goes when the
// connector moves out of boot.
func computerUnavailable() error { return workspacect.StoreUnavailable() }
func computerFailure(err error) error {
	var failure *authority.Failure
	if errors.As(err, &failure) && failure != nil {
		if failure.Source == "approval-refresh" {
			return &workspacect.Failure{Code: failure.Code, Source: "authority-store", Retry: "never"}
		}
		// Connector lifetime withdrawal is an unavailable current authority,
		// expressed through the existing public workspace refusal vocabulary.
		if failure.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" && failure.Source == "connector-owner" {
			return workspacect.StoreUnavailable()
		}
		return &workspacect.Failure{Code: failure.Code, Source: failure.Source, Retry: "never"}
	}
	return err // No unclassified error establishes an absent owner or replay.
}
func (r *ComputerRoute) selectContract(ctx context.Context, expected computerport.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
	if r == nil || r.issuer == nil {
		return nil, workspacect.StoreUnavailable()
	}
	// Exactly one immutable ordinary read lease for this entire parsed operation.
	// Computer's snapshot gate encloses the existing Task/Chat no-IO owner gate.
	lease, err := r.admit(ctx, kind)
	return r.contractForLease(lease, err, expected)
}

func (r *ComputerRoute) selectCatalogueContract(ctx context.Context, expected computerport.TaskBinding) (*workspacect.Contract, error) {
	if r == nil || r.issuer == nil {
		return nil, workspacect.StoreUnavailable()
	}
	lease, err := r.admitCatalogue(ctx)
	return r.contractForLease(lease, err, expected)
}

func (r *ComputerRoute) contractForLease(lease *execution.Lease, err error, expected computerport.TaskBinding) (*workspacect.Contract, error) {
	if err != nil {
		return nil, computerFailure(err)
	}
	if lease.Binding() != expected {
		return nil, &workspacect.Failure{Code: "AUTHORITY_TASK_MISMATCH", Source: "task-grant", Retry: "never"}
	}
	service, err := workspacesvc.NewForExecution(lease, r.workspace, r.clock)
	if err != nil {
		return nil, computerFailure(err)
	}
	return workspacect.New(service), nil
}

// Only trusted composition selects this pre-admission join. A fixed lease never
// calls it again at disclosure, cancellation or publication.
func (r *ComputerRoute) admit(ctx context.Context, kind authority.Capability) (*execution.Lease, error) {
	if r.beforeAdmission != nil {
		if err := r.beforeAdmission(ctx); err != nil {
			return nil, err
		}
	}
	return r.issuer.Admit(ctx, kind)
}

func (r *ComputerRoute) admitCatalogue(ctx context.Context) (*execution.Lease, error) {
	if r.beforeAdmission != nil {
		if err := r.beforeAdmission(ctx); err != nil {
			return nil, err
		}
	}
	return r.issuer.AdmitCatalogue(ctx)
}
func operationBinding(owner, session, task string, epoch uint64, participant, turn string) computerport.TaskBinding {
	return computerport.TaskBinding{Identity: authority.Identity{OwnerID: owner, SessionID: session, TaskID: task, TaskEpoch: epoch}, ParticipantID: participant, TurnID: turn}
}

// Methods is explicit registration for a previously selected live route. Missing
// legitimate state is not filled by a default participant or latest-task lookup.
// Root Serve does not adopt this preparation until its trusted ingress is wired.
func (r *ComputerRoute) Methods(peer wire.Context) map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.workspace.search": desktop.SearchMethod(func(ctx context.Context, in workspacect.SearchRequest) (*workspacect.Contract, error) {
			return r.selectContract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Search)
		}, peer),
		"computer.workspace.list": desktop.ListMethod(func(ctx context.Context, in workspacect.ListRequest) (*workspacect.Contract, error) {
			return r.selectContract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.List)
		}, peer),
		"computer.workspace.read": desktop.ReadMethodForOperation(func(ctx context.Context, op desktop.ReadOperation) (*workspacect.Contract, error) {
			in := op.Input
			return r.selectContract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Read)
		}, peer),
		"computer.workspace.readdiagnosticauthorize": desktop.ReadDiagnosticAuthorizationMethod(func(ctx context.Context, op desktop.ReadOperation) (*workspacect.Contract, error) {
			in := op.Input
			return r.selectContract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Read)
		}),
		"computer.workspace.catalogue": desktop.CatalogueMethod(func(ctx context.Context, in workspacect.CatalogueRequest) (*workspacect.Contract, error) {
			return r.selectCatalogueContract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID))
		}, peer),
		"computer.workspace.bootstrap": desktop.BootstrapMethod(func(ctx context.Context, in workspacect.BootstrapRequest) (*workspacect.Contract, error) {
			return r.selectContract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Read)
		}, peer),
	}
}

// The connector process family's boot names stay for the self-test paths and
// the connector route; each is temporary until P9. They read boot state when
// called and add no decision of their own.

func (s *computerConnector) startQualifiedShell(ctx context.Context, slot *connectorSlot, current connectordomain.Execution, operation, call string, request connectorShellRequest, selectLaunch connectorShellSelection) (*processct.StartResponse, error) {
	return s.startQualifiedShellForRun(ctx, slot, current, operation, call, request, selectLaunch, nil)
}

func (s *computerConnector) startQualifiedShellForRun(ctx context.Context, slot *connectorSlot, current connectordomain.Execution, operation, call string, request connectorShellRequest, selectLaunch connectorShellSelection, run *selfTestRunLease) (*processct.StartResponse, error) {
	return processct.ConnectorShell(s.processConnector().Shell(ctx, processsvc.ShellCommand{Slot: s.processSlot(slot), OperationID: operation, CallID: call, Input: request,
		Select: shellSelection(selectLaunch), Run: s.processRun(run),
		Confirm: func(ctx context.Context) error { return s.checkMutationSlot(ctx, slot, current) }}))
}

func (s *computerConnector) observeProcess(ctx context.Context, slot *connectorSlot, operation string, request processct.ReadRequest) (*processct.ReadResponse, error) {
	return processct.ConnectorRead(s.processConnector().Read(ctx, processsvc.ReadQuery{Slot: s.processSlot(slot), OperationID: operation, Request: processsvc.ReadRequest(request)}))
}

func (s *computerConnector) cancelProcess(ctx context.Context, slot *connectorSlot, cancelOperation, operation, handle string) (*processct.CancelResponse, error) {
	return processct.ConnectorCancel(s.processConnector().Cancel(ctx, processsvc.CancelCommand{Slot: s.processSlot(slot), CancelOperationID: cancelOperation, OperationID: operation, Handle: handle}))
}

func (s *computerConnector) drainProcessesForRetirement(ctx context.Context) error {
	_, err := s.processConnector().Drain(ctx, processsvc.DrainCommand{})
	return err
}

func (s *computerConnector) processAuditMethod() desktop.Method {
	return connectordesktop.AuditMethod(s.lifetime, s.processConnector)
}

func connectorProcessOutcome(value any, err error) (*desktop.Outcome, error) {
	return connectordesktop.ProcessOutcome(value, err)
}

func connectorProcessRefusal(code string) error {
	return &processct.Failure{Code: code, Outcome: "refused", Retry: "never"}
}

// processRetirement is the refusal a failed process drain leaves on the ledger.
func processRetirement() error {
	return &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
}

// runOwnsAdmission reports, with the ledger lock held, whether the self-test
// run owns connector admission now.
func (s *computerConnector) runOwnsAdmission(run *selfTestRunLease) bool {
	ledger := s.mutations
	return ledger.selfTestRun == run && run.ledger == ledger && run.active && run.ctx.Err() == nil && !run.cleanupStarted && !ledger.stagePending && !ledger.stageClosed && ledger.scratchPreflight == nil
}

// The connector mutation family's boot names stay for the self-test and chat
// paths; each is temporary until P9.

func (s *computerConnector) mutate(ctx context.Context, slot *connectorSlot, operation, call string, request mutationct.ConnectorRequest) (*mutationct.ConnectorResponse, error) {
	return s.mutateForSelfTest(ctx, slot, operation, call, request, nil, nil)
}

func (s *computerConnector) mutateForSelfTest(ctx context.Context, slot *connectorSlot, operation, call string, request mutationct.ConnectorRequest, run *selfTestRunLease, bounded *selfTestBoundWorkspace) (*mutationct.ConnectorResponse, error) {
	return mutationct.ConnectorMutate(s.mutationConnector().Mutate(ctx, mutationsvc.MutateCommand{Slot: s.processSlot(slot), OperationID: operation, CallID: call,
		Request: mutationct.AppConnectorRequest(request), Run: s.mutationRun(run, bounded, request.Operation)}))
}

func (s *computerConnector) observeMutation(ctx context.Context, slot *connectorSlot, operation string, request mutationct.ConnectorObservation) (*mutationct.ConnectorResponse, error) {
	return mutationct.ConnectorObserve(s.mutationConnector().Observe(ctx, mutationsvc.ObserveQuery{Slot: s.processSlot(slot), OperationID: operation, Request: mutationct.AppConnectorObservation(request)}))
}

func (s *computerConnector) mutationMethods(slot *connectorSlot) map[string]desktop.Method {
	return connectordesktop.Mutation{Connector: s.mutationConnector, Slot: s.processSlot(slot),
		Check: func(ctx context.Context, current connectordomain.Execution) error {
			return s.checkMutationSlot(ctx, slot, current)
		}}.Methods()
}
