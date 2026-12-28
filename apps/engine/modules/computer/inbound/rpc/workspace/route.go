package workspace

import (
	"context"
	"errors"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Route serves the workspace over one route. The zero value has none and
// refuses every operation.
type Route struct{ route *execution.Route }

// RouteOf serves the workspace over route.
func RouteOf(route *execution.Route) Route { return Route{route: route} }

// RouteFailure is a route's refusal in the workspace vocabulary. An unclassified
// error stays itself.
func RouteFailure(err error) error {
	err = execution.RouteRefusal(err)
	var failure *authority.Failure
	if !errors.As(err, &failure) || failure == nil {
		return err
	}
	return &workspacect.Failure{Code: failure.Code, Source: failure.Source, Retry: "never"}
}

// Over serves a copy of the route as it is now with another workspace.
func (r Route) Over(native store.Workspace) Route { return RouteOf(r.route.Over(native)) }

// Contract selects the workspace contract of one ordinary operation.
func (r Route) Contract(ctx context.Context, expected peerport.TaskBinding, kind authority.Capability) (*workspacect.Contract, error) {
	lease, err := r.route.Select(ctx, expected, kind)
	return r.leased(lease, err)
}

// Catalogue selects the workspace contract of one catalogue operation.
func (r Route) Catalogue(ctx context.Context, expected peerport.TaskBinding) (*workspacect.Contract, error) {
	lease, err := r.route.SelectCatalogue(ctx, expected)
	return r.leased(lease, err)
}

func (r Route) leased(lease *execution.Lease, err error) (*workspacect.Contract, error) {
	if err != nil {
		return nil, RouteFailure(err)
	}
	service, err := workspacesvc.NewForExecution(lease, r.route.Workspace, r.route.Clock)
	if err != nil {
		return nil, RouteFailure(err)
	}
	return workspacect.New(service), nil
}

// ReadOver reads one file over the selected route, for a caller in this process.
// It passes the same admission as the read method.
func ReadOver(selected func() (*execution.Route, error)) func(context.Context, workspacect.ReadRequest) (*workspacect.ReadResponse, error) {
	return func(ctx context.Context, in workspacect.ReadRequest) (*workspacect.ReadResponse, error) {
		route, err := selected()
		if err != nil {
			return nil, RouteFailure(err)
		}
		contract, err := RouteOf(route).readContract(ctx, in)
		if err != nil {
			return nil, err
		}
		return contract.Read(ctx, in)
	}
}

func operationBinding(owner, session, task string, epoch uint64, participant, turn string) peerport.TaskBinding {
	return peerport.TaskBinding{Identity: authority.Identity{OwnerID: owner, SessionID: session, TaskID: task, TaskEpoch: epoch}, ParticipantID: participant, TurnID: turn}
}

// ReadAuthorization checks the route's current authority over one read and opens
// nothing. It is no method of a connection: the operations log answers a
// diagnostic lookup under it, and finds none where composition gave none.
func (r Route) ReadAuthorization(typed Typed) envelope.Method {
	if typed.ReadAuthorization == nil {
		return envelope.Method{}
	}
	return typed.ReadAuthorization(r.readContract)
}

// readContract takes the lease of one read.
func (r Route) readContract(ctx context.Context, in workspacect.ReadRequest) (*workspacect.Contract, error) {
	return r.Contract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Read)
}

// listContract takes the lease of one list.
func (r Route) listContract(ctx context.Context, in workspacect.ListRequest) (*workspacect.Contract, error) {
	return r.Contract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.List)
}

// searchContract takes the lease of one search.
func (r Route) searchContract(ctx context.Context, in workspacect.SearchRequest) (*workspacect.Contract, error) {
	return r.Contract(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID), authority.Search)
}

// catalogueContract takes the lease of one catalogue.
func (r Route) catalogueContract(ctx context.Context, in workspacect.CatalogueRequest) (*workspacect.Contract, error) {
	return r.Catalogue(ctx, operationBinding(in.OwnerID, in.SessionID, in.TaskID, in.TaskEpoch, in.ParticipantID, in.TurnID))
}

// bootstrapContract takes the lease of one bootstrap.
func (r Route) bootstrapContract(ctx context.Context, in workspacect.BootstrapRequest) (*workspacect.Contract, error) {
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
func (r Route) Methods(peer wire.Context, typed Typed) map[string]envelope.Method {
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

// Slot serves the workspace of the route of one connector slot: the methods of
// its socket, and the check of one read that the operations log asks for.
func Slot(typed Typed) func(*execution.Route, wire.Context) (map[string]envelope.Method, envelope.Method) {
	return func(route *execution.Route, peer wire.Context) (map[string]envelope.Method, envelope.Method) {
		served := RouteOf(route)
		return served.Methods(peer, typed), served.ReadAuthorization(typed)
	}
}

// Selected serves the workspace methods on the route selected when each call
// arrives, never on a startup route or a mutable method map; the selected route
// itself rechecks its immutable fence. No selected route is unavailable.
func Selected(peer wire.Context, typed Typed, selected func() (*execution.Route, error)) map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	// The names alone: no route is asked before a call.
	for name := range (Route{}).Methods(peer, typed) {
		methods[name] = envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			route, err := selected()
			if err != nil {
				err = RouteFailure(err)
				var failure *workspacect.Failure
				if errors.As(err, &failure) {
					return &envelope.Outcome{Status: "unavailable", Code: failure.Code}, nil
				}
				return nil, err
			}
			return RouteOf(route).Methods(peer, typed)[name].Handle(ctx, r)
		}}
	}
	return methods
}
