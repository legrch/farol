package connector

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Route belongs to trusted root composition. It captures the selected live
// Task/Chat owner and native Computer owner; wire IDs select neither. It owns
// no positive admission cache and never opens, restores or repairs state.
type Route struct {
	Issuer *execution.Service
	// Sealed is the issuer's own approval ceiling, kept only to explain a
	// refusal it already made; it never admits, renews or widens anything.
	Sealed    authority.Approval
	Workspace store.Workspace
	Clock     port.Clock
	// BeforeAdmission is the join only trusted composition selects. A fixed
	// lease never calls it again at disclosure, cancellation or publication.
	BeforeAdmission func(context.Context) error
}

// NewRoute builds a route over existing consumer ports.
func NewRoute(access repo.AccessRepository, current peerport.CurrentTaskAdmission, seal execution.Ceiling, native store.Workspace, clock port.Clock) (*Route, error) {
	if native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	issuer, err := execution.New(access, current, clock, seal)
	if err != nil {
		return nil, RouteFailure(err)
	}
	return &Route{Issuer: issuer, Sealed: seal.Approval.Clone(), Workspace: native, Clock: clock}, nil
}

// Owned refuses a composition that lacks one of its concrete owners.
// Composition reports each one's presence before it is boxed into a port.
func Owned(present ...bool) error {
	if slices.Contains(present, false) {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// ChatHost is what composition reads of the Chat host whose turns the read
// intents of a root become.
type ChatHost struct {
	Facade bool
	Peer   wire.Context
	Owner  string
}

// Serves refuses a Chat host without its facade, or one of another backend or
// owner than the Computer root.
func (h ChatHost) Serves(peer wire.Context, owner string) error {
	if !h.Facade || h.Peer != peer || h.Owner != owner {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// Holder keeps the one route an admission of a root installed, under that
// root's state gate. A wire ID selects none of it.
type Holder struct {
	state   sync.Locker
	unknown func() bool
	route   *Route // guarded by state
}

// NewHolder holds no route yet. state is the root's state gate and unknown reads
// the root's uncertainty with that gate held.
func NewHolder(state sync.Locker, unknown func() bool) *Holder {
	return &Holder{state: state, unknown: unknown}
}

// Install replaces the held route. It takes no gate: the caller holds the state
// gate, inside the commit of the admission that selected the route.
func (h *Holder) Install(route *Route) { h.route = route }

// Selected is the installed route of a known root, read under the state gate. An
// unknown root serves none.
func (h *Holder) Selected() (*Route, error) {
	h.state.Lock()
	defer h.state.Unlock()
	if h.unknown() || h.route == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return h.route, nil
}

// Read reads one file over the installed route, for a caller in this process. It
// passes the same admission as the read method.
func (h *Holder) Read(ctx context.Context, in workspacect.ReadRequest) (*workspacect.ReadResponse, error) {
	route, err := h.Selected()
	if err != nil {
		return nil, err
	}
	contract, err := route.Contract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Read)
	if err != nil {
		return nil, err
	}
	return contract.Read(ctx, in)
}

// RouteFailure is a route's refusal in the workspace vocabulary. No
// unclassified error establishes an absent owner or replay.
func RouteFailure(err error) error {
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
	return err
}

// Over is a copy of the route as it is now with another workspace.
func (r *Route) Over(native store.Workspace) *Route {
	selected := *r
	selected.Workspace = native
	return &selected
}

// Contract selects the workspace contract of one ordinary operation.
func (r *Route) Contract(ctx context.Context, expected peerport.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
	if r == nil || r.Issuer == nil {
		return nil, workspacect.StoreUnavailable()
	}
	// Exactly one immutable ordinary read lease for this entire parsed operation.
	// Computer's snapshot gate encloses the existing Task/Chat no-IO owner gate.
	lease, err := r.Admit(ctx, kind)
	return r.contractForLease(lease, err, expected)
}

// Catalogue selects the workspace contract of one catalogue operation.
func (r *Route) Catalogue(ctx context.Context, expected peerport.TaskBinding) (*workspacect.Contract, error) {
	if r == nil || r.Issuer == nil {
		return nil, workspacect.StoreUnavailable()
	}
	lease, err := r.AdmitCatalogue(ctx)
	return r.contractForLease(lease, err, expected)
}

func (r *Route) contractForLease(lease *execution.Lease, err error, expected peerport.TaskBinding) (*workspacect.Contract, error) {
	if err != nil {
		return nil, RouteFailure(err)
	}
	if lease.Binding() != expected {
		return nil, &workspacect.Failure{Code: "AUTHORITY_TASK_MISMATCH", Source: "task-grant", Retry: "never"}
	}
	service, err := workspacesvc.NewForExecution(lease, r.Workspace, r.Clock)
	if err != nil {
		return nil, RouteFailure(err)
	}
	return workspacect.New(service), nil
}

// Admit joins the pre-admission step and admits one lease of kind.
func (r *Route) Admit(ctx context.Context, kind authority.Capability) (*execution.Lease, error) {
	if r.BeforeAdmission != nil {
		if err := r.BeforeAdmission(ctx); err != nil {
			return nil, err
		}
	}
	admitted, err := r.Issuer.Admit(ctx, execution.AdmitQuery{Kind: kind})
	if err != nil {
		return nil, err
	}
	return admitted.Lease, nil
}

// AdmitCatalogue joins the pre-admission step and admits one catalogue lease.
func (r *Route) AdmitCatalogue(ctx context.Context) (*execution.Lease, error) {
	if r.BeforeAdmission != nil {
		if err := r.BeforeAdmission(ctx); err != nil {
			return nil, err
		}
	}
	admitted, err := r.Issuer.AdmitCatalogue(ctx, execution.AdmitCatalogueQuery{})
	if err != nil {
		return nil, err
	}
	return admitted.Lease, nil
}

func operationBinding(owner, session, task string, epoch uint64, participant, turn string) peerport.TaskBinding {
	return peerport.TaskBinding{Identity: authority.Identity{OwnerID: owner, SessionID: session, TaskID: task, TaskEpoch: epoch}, ParticipantID: participant, TurnID: turn}
}

// ReadAuthorization checks the route's current authority over one read and opens
// nothing. It is no method of a connection: the operations log answers a
// diagnostic lookup under it, and finds none where composition gave none.
func (r *Route) ReadAuthorization(typed Typed) envelope.Method {
	if typed.ReadAuthorization == nil {
		return envelope.Method{}
	}
	return typed.ReadAuthorization(r.readContract)
}

// readContract takes the lease of one read.
func (r *Route) readContract(ctx context.Context, in workspacect.ReadRequest) (*workspacect.Contract, error) {
	return r.Contract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Read)
}

// listContract takes the lease of one list.
func (r *Route) listContract(ctx context.Context, in workspacect.ListRequest) (*workspacect.Contract, error) {
	return r.Contract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.List)
}

// searchContract takes the lease of one search.
func (r *Route) searchContract(ctx context.Context, in workspacect.SearchRequest) (*workspacect.Contract, error) {
	return r.Contract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Search)
}

// catalogueContract takes the lease of one catalogue.
func (r *Route) catalogueContract(ctx context.Context, in workspacect.CatalogueRequest) (*workspacect.Contract, error) {
	return r.Catalogue(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID))
}

// bootstrapContract takes the lease of one bootstrap.
func (r *Route) bootstrapContract(ctx context.Context, in workspacect.BootstrapRequest) (*workspacect.Contract, error) {
	return r.Contract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Read)
}

// Typed are the calls composition opened on the module's typed contract. One it
// did not open is nil and is not offered.
type Typed struct {
	Read      func(workspacect.Factory[workspacect.ReadRequest], wire.Context) envelope.Method
	List      func(workspacect.Factory[workspacect.ListRequest], wire.Context) envelope.Method
	Search    func(workspacect.Factory[workspacect.SearchRequest], wire.Context) envelope.Method
	Catalogue func(workspacect.Factory[workspacect.CatalogueRequest], wire.Context) envelope.Method
	Bootstrap func(workspacect.Factory[workspacect.BootstrapRequest], wire.Context) envelope.Method
	// ReadAuthorization is the check beside the read, which no connection offers.
	ReadAuthorization func(workspacect.Factory[workspacect.ReadRequest]) envelope.Method
}

// Methods is explicit registration for a previously selected live route. Missing
// legitimate state is not filled by a default participant or latest-task lookup.
// Each is a read with its own lease, so one connection runs them beside each
// other; Selected, the host pipe's, serves them one at a time.
func (r *Route) Methods(peer wire.Context, typed Typed) map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	if typed.Read != nil {
		methods["computer.workspace.read"] = typed.Read(r.readContract, peer)
	}
	if typed.List != nil {
		methods["computer.workspace.list"] = typed.List(r.listContract, peer)
	}
	if typed.Search != nil {
		methods["computer.workspace.search"] = typed.Search(r.searchContract, peer)
	}
	if typed.Catalogue != nil {
		methods["computer.workspace.catalogue"] = typed.Catalogue(r.catalogueContract, peer)
	}
	if typed.Bootstrap != nil {
		methods["computer.workspace.bootstrap"] = typed.Bootstrap(r.bootstrapContract, peer)
	}
	for name, method := range methods {
		method.Shared = true
		methods[name] = method
	}
	return methods
}

// Selected serves the workspace methods on the route selected when each call
// arrives, never on a startup route or a mutable method map; the selected route
// itself rechecks its immutable fence. No selected route is unavailable.
func Selected(peer wire.Context, typed Typed, selected func() (*Route, error)) map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	// The names alone: no route is asked before a call.
	for name := range (*Route)(nil).Methods(peer, typed) {
		methods[name] = envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			route, err := selected()
			if err != nil {
				var failure *workspacect.Failure
				if errors.As(err, &failure) {
					return &envelope.Outcome{Status: "unavailable", Code: failure.Code}, nil
				}
				return nil, err
			}
			return route.Methods(peer, typed)[name].Handle(ctx, r)
		}}
	}
	return methods
}
