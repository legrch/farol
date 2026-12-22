package boot

import (
	"context"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatct "github.com/legrch/farol/modules/chat/contracts/admission"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/app/services/publication"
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
	systemclock "github.com/legrch/farol/pkg/clock"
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

// drainProcessesForRetirement drains the connector process operations for a
// native retirement; temporary until P10, when retirement wires the process
// service itself.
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

// The connector mutation family's boot names stay for the Chat relay and
// the self-test plan's mutation read; each is temporary until P10.

func (s *computerConnector) mutate(ctx context.Context, slot *connectorSlot, operation, call string, request mutationct.ConnectorRequest) (*mutationct.ConnectorResponse, error) {
	return mutationct.ConnectorMutate(s.mutationConnector().Mutate(ctx, mutationsvc.MutateCommand{Slot: s.processSlot(slot), OperationID: operation, CallID: call,
		Request: mutationct.AppConnectorRequest(request)}))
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

// computerRoot builds the root's publication service over the root's lock
// instances. Its claim set is the root's one claim set, gated by the root
// state lock, so a poison and a claim stay one serialized decision. The
// Store, identity and clock are read from the root when used.
func computerRoot(root *ComputerIngress) (*publication.Service, error) {
	return publication.New(publication.Dependencies{Effects: &root.effects, Projection: &root.approvalProjection, Fence: &root.guard.mu, State: &root.mu,
		Claims: root.claimSet, Store: heldStore(root), Codec: connectordesktop.Digest{}, Identity: root.publicationIdentity,
		Clock: root.publicationClock, Timers: systemclock.System{}, NewID: desktop.NewID, Unavailable: workspacect.StoreUnavailable,
		PublicationUnknown: publicationUnknown})
}

// heldStore adapts the Store the root holds when it is used.
func heldStore(root *ComputerIngress) accessrepo.Publication {
	return accessrepo.NewPublication(func() accessrepo.Held { return root.store }, workspacect.StoreUnavailable)
}

// claimSet builds the root's one claim set over the service's state gate.
func (s *ComputerIngress) claimSet(state publication.Gate, revoked func() bool) (publication.Claims, error) {
	var err error
	s.operations, err = operationsvc.New(operationsvc.Dependencies{Gate: state, Revoked: revoked, Valid: desktop.ValidID, Unavailable: workspacect.StoreUnavailable})
	return publication.ClaimFunc(s.claim), err
}

// publicationIdentity is the root identity a publication belongs to.
func (s *ComputerIngress) publicationIdentity() computerport.PublicationIdentity {
	return computerport.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

// held reads the root state under the gates the caller holds (see
// publication.HeldResult).
func (s *ComputerIngress) held(q publication.HeldQuery) publication.HeldResult {
	out, err := s.root.Held(context.Background(), q)
	if err != nil {
		return publication.HeldResult{}
	}
	return *out
}

// unknown reads the root's uncertainty; the caller holds mu.
func (s *ComputerIngress) unknown() bool { return s.held(publication.HeldQuery{State: true}).Unknown }

// retiring reads the root's retirement; the caller holds effects.
func (s *ComputerIngress) retiring() bool {
	return s.held(publication.HeldQuery{Effects: true}).Retiring
}

// snapshot copies the record and the uncertainty under mu.
func (s *ComputerIngress) snapshot() publication.SnapshotResult {
	out, err := s.root.Snapshot(context.Background(), publication.SnapshotQuery{})
	if err != nil {
		return publication.SnapshotResult{}
	}
	return *out
}

// withCurrent runs inspect over the current root state under guard.mu, then
// mu.
func (s *ComputerIngress) withCurrent(inspect func(publication.Current) error) error {
	_, err := s.root.WithCurrent(context.Background(), publication.WithCurrentQuery{Inspect: inspect})
	return err
}

// inactive reports whether fence may start a publication or an admission.
func (s *ComputerIngress) inactive(fence uint64) bool {
	out, err := s.root.Inactive(context.Background(), publication.InactiveQuery{Fence: fence})
	if err != nil {
		return false
	}
	return out.Inactive
}

// active reports whether fence is the active revision.
func (s *ComputerIngress) active(fence uint64) bool {
	out, err := s.root.Active(context.Background(), publication.ActiveQuery{Fence: fence})
	if err != nil {
		return false
	}
	return out.Active
}

// activate activates the exact withdrawn revision fence.
func (s *ComputerIngress) activate(fence uint64) error {
	_, err := s.root.Activate(context.Background(), publication.ActivateCommand{Fence: fence})
	return err
}

// admission binds current to the exact revision fence.
func (s *ComputerIngress) admission(fence uint64, current computerport.CurrentTaskAdmission) computerport.CurrentTaskAdmission {
	out, err := s.root.Admission(context.Background(), publication.AdmissionQuery{Fence: fence, Current: current})
	if err != nil {
		return nil
	}
	return out.Admission
}

// commit installs a known effect at fence, or marks the root unknown when
// the fence crossed it.
func (s *ComputerIngress) commit(fence uint64, activate bool, install func()) error {
	_, err := s.root.Commit(context.Background(), publication.CommitCommand{Fence: fence, Activate: activate, Install: install})
	return err
}

// The claim set records every consumed operation ID for this backend lifetime.
// Nothing is evicted and no count refuses a claim: an ID stays claimed until the
// process exits, so a late or lost reply can never mint replacement work. Each
// entry is a fixed-size digest plus one state byte. A durable operation-ID
// record is deferred; a restart empties the set exactly as before. Connector
// Close, read-intent withdrawal and authority Deactivate claim like any other
// call: with no capacity to reach they need no reserve.
func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: operation})
	return err
}
