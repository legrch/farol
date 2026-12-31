package workspace

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// workspaces is what this package asks of the workspace service under the lease of
// one call.
type workspaces interface {
	AuthorizeReadDiagnostic(context.Context, workspacesvc.AuthorizeReadDiagnosticQuery) (*workspacesvc.AuthorizeReadDiagnosticResult, error)
	Bootstrap(context.Context, workspacesvc.BootstrapQuery) (*workspacesvc.BootstrapResult, error)
	Catalogue(context.Context, workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error)
	List(context.Context, workspacesvc.ListQuery) (*workspacesvc.ListResult, error)
	Read(context.Context, workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error)
	Search(context.Context, workspacesvc.SearchQuery) (*workspacesvc.SearchResult, error)
}

// taking takes the lease of one operation and gives the use cases under it. The
// owner of a call is trusted: what its request names is correlation, which
// proves no admission and selects no other root. Nothing keeps the use cases for
// its next operation.
type taking func(ctx context.Context, expected authority.Binding, kind authority.Capability) (workspaces, error)

// catalogued is the kind of the catalogue's lease, which no one capability names.
const catalogued authority.Capability = ""

// Route serves the workspace over one route. The zero value has none and
// refuses every operation.
type Route struct{ take taking }

// RouteFailure is a route's refusal in the workspace vocabulary. An unclassified
// error stays itself.
func RouteFailure(err error) error {
	err = authority.RouteRefusal(err)
	var failure *authority.Failure
	if !errors.As(err, &failure) || failure == nil {
		return err
	}
	return &workspacedomain.Failure{Code: failure.Code, Source: failure.Source, Retry: "never"}
}

// RouteOf serves the workspace over route.
func RouteOf(route *execution.Capability) Route {
	var parts workspacesvc.Dependencies
	// A route that was not built selects nothing, so its parts are never read.
	if route != nil {
		parts = workspacesvc.Dependencies{Workspace: route.Workspace, Clock: route.Clock}
	}
	service := workspacesvc.New(parts)
	return Route{take: func(ctx context.Context, expected authority.Binding, kind authority.Capability) (workspaces, error) {
		var lease *execution.Lease
		var err error
		if kind == catalogued {
			lease, err = route.SelectCatalogue(ctx, expected)
		} else {
			lease, err = route.Select(ctx, expected, kind)
		}
		if err != nil {
			return nil, RouteFailure(err)
		}
		leased, err := workspacesvc.For(service, lease)
		if err != nil {
			return nil, RouteFailure(err)
		}
		return leased, nil
	}}
}

// ReadOver reads one file over the selected route, for a caller in this process.
// It passes the same admission as the read method.
func ReadOver(selected func() (*execution.Capability, error)) func(context.Context, workspacect.ReadRequest) (*workspacect.ReadResponse, error) {
	return func(ctx context.Context, in workspacect.ReadRequest) (*workspacect.ReadResponse, error) {
		route, err := selected()
		if err != nil {
			return nil, published(RouteFailure(err))
		}
		expected := authority.Binding{Identity: authority.Identity{OwnerID: in.OwnerID, SessionID: in.SessionID, TaskID: in.TaskID, TaskEpoch: in.TaskEpoch}, ParticipantID: in.ParticipantID, TurnID: in.TurnID}
		service, err := RouteOf(route).take(ctx, expected, authority.Read)
		if err != nil {
			return nil, published(err)
		}
		out, err := workspacect.New(service).Read(ctx, in)
		if err != nil {
			return nil, published(err)
		}
		return out, nil
	}
}

// published is a refusal as the module publishes it to a neighbor. Any other
// error stays itself.
func published(err error) error {
	var decided *workspacedomain.Failure
	if !errors.As(err, &decided) || decided == nil {
		return err
	}
	return &workspacect.Failure{Code: decided.Code, Source: decided.Source, Retry: decided.Retry, Excluded: decided.Excluded}
}

// identified is what every request of a method names about its caller.
type identified interface {
	GetOwnerId() string
	GetSessionId() string
	GetTaskId() string
	GetTaskEpoch() uint64
	GetParticipantId() string
	GetTurnId() string
}

// bindingOf is the binding a request expects of its lease.
func bindingOf(in identified) authority.Binding {
	return authority.Binding{Identity: authority.Identity{OwnerID: in.GetOwnerId(), SessionID: in.GetSessionId(), TaskID: in.GetTaskId(), TaskEpoch: in.GetTaskEpoch()},
		ParticipantID: in.GetParticipantId(), TurnID: in.GetTurnId()}
}

// Typed are the calls composition opened on the module's typed contract. One it
// did not open is nil and is not offered.
type Typed struct {
	Read      func(Route, wire.Context) envelope.Method
	List      func(Route, wire.Context) envelope.Method
	Search    func(Route, wire.Context) envelope.Method
	Catalogue func(Route, wire.Context) envelope.Method
	Bootstrap func(Route, wire.Context) envelope.Method
}

// Methods is explicit registration for a previously selected live route. Missing
// legitimate state is not filled by a default participant or latest-task lookup.
// Each is a read with its own lease, so one connection runs them beside each
// other; Selected, the host pipe's, serves them one at a time.
func (r Route) Methods(peer wire.Context, typed Typed) map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	if typed.Read != nil {
		methods["computer.workspace.read"] = typed.Read(r, peer)
	}
	if typed.List != nil {
		methods["computer.workspace.list"] = typed.List(r, peer)
	}
	if typed.Search != nil {
		methods["computer.workspace.search"] = typed.Search(r, peer)
	}
	if typed.Catalogue != nil {
		methods["computer.workspace.catalogue"] = typed.Catalogue(r, peer)
	}
	if typed.Bootstrap != nil {
		methods["computer.workspace.bootstrap"] = typed.Bootstrap(r, peer)
	}
	for name, method := range methods {
		method.Shared = true
		methods[name] = method
	}
	return methods
}

// Slot serves the workspace of the route of one connector slot: the methods of
// its socket, and the check of one read that the operations log asks for.
func Slot(typed Typed) func(Route, wire.Context) (map[string]envelope.Method, func(context.Context, *computerv1.ReadRequest) string) {
	return func(served Route, peer wire.Context) (map[string]envelope.Method, func(context.Context, *computerv1.ReadRequest) string) {
		return served.Methods(peer, typed), served.Authorize
	}
}

// Selected serves the workspace methods on the route selected when each call
// arrives, never on a startup route or a mutable method map; the selected route
// itself rechecks its immutable fence. No selected route is unavailable.
func Selected(peer wire.Context, typed Typed, selected func() (*execution.Capability, error)) map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	// The names alone: no route is asked before a call.
	for name := range (Route{}).Methods(peer, typed) {
		methods[name] = envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			route, err := selected()
			if err != nil {
				err = RouteFailure(err)
				var failure *workspacedomain.Failure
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
