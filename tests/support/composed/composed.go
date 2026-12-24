// Package composed builds the owners of a Computer root for the tests that
// compose such a root themselves, over doubles that apps/engine/boot/container does not
// take. It is the one copy of those parts of boot's wiring. A test in
// apps/engine/boot/container compares the two and fails where one binds what the other does
// not.
package composed

import (
	"cmp"
	"context"

	"connectrpc.com/connect/v2"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	execution "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/contracts/approval"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	auditdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/audit"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	settingsdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/task/desktop/delegation"
	taskpublication "github.com/legrch/farol/apps/engine/modules/task/desktop/publication"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peer/publication"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/socket"
	"github.com/legrch/netgex/rpc"
)

// TypedCalls opens the calls of the typed Computer contract.
func TypedCalls() (connectordesktop.Typed, error) {
	server := connect.NewServer()
	workspacerpc.Register(server)
	opened, err := rpc.Bind(server, workspacerpc.OuterName,
		computerv1connect.WorkspaceServiceReadProcedure,
		computerv1connect.WorkspaceServiceListProcedure,
		computerv1connect.WorkspaceServiceSearchProcedure,
		computerv1connect.WorkspaceServiceCatalogueProcedure,
		computerv1connect.WorkspaceServiceBootstrapProcedure,
	)
	if err != nil {
		return connectordesktop.Typed{}, err
	}
	return connectordesktop.Typed{Read: workspacerpc.Read(opened), List: workspacerpc.List(opened), Search: workspacerpc.Search(opened),
		Catalogue: workspacerpc.Catalogue(opened), Bootstrap: workspacerpc.Bootstrap(opened),
		ReadAuthorization: workspacerpc.ReadAuthorization}, nil
}

// Published is what a connector's socket may serve.
func Published() (socket.Published, error) {
	return socket.Publish(connectordesktop.Published(), auditdesktop.Published(), delegation.Published())
}

// Dial starts real connector endpoints that serve the published methods, each
// connection as members makes it.
func Dial(members socket.Sessions) (func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), error) {
	published, err := Published()
	if err != nil {
		return nil, err
	}
	return connectordesktop.Listen(published, members), nil
}

// Root is what the owners of one Computer root share: its gates and what it
// holds when they ask. Clock may answer nil, and the Store's clock then serves.
type Root struct {
	Effects, Fence, State publication.Gate
	Projection            publication.RWGate
	Store                 func() accessrepo.Held
	Native                func() computerstore.Workspace
	Clock                 func() computerport.Clock
	Identity              func() computerrepo.PublicationIdentity
	Claim                 func(operation string) error
	Route                 func() *connectordesktop.Holder
}

// HeldStore adapts the Store the root holds when it is used.
func (r Root) HeldStore() accessrepo.Publication {
	return accessrepo.NewPublication(r.Store, workspacect.StoreUnavailable)
}

// SelectedClock is the root's clock, or the Store's when none was selected.
func (r Root) SelectedClock() computerport.Clock {
	return cmp.Or(r.Clock(), computerport.Clock(accessrepo.Clock{}))
}

// Publication is what the root's publication service runs over. keep gets the
// claim set that is built with it.
func (r Root) Publication(keep func(*operationsvc.Service)) publication.Dependencies {
	return publication.Dependencies{Effects: r.Effects, Projection: r.Projection, Fence: r.Fence, State: r.State,
		Claims: func(state publication.Gate, revoked func() bool) (publication.Claims, error) {
			operations, err := operationsvc.New(operationsvc.Dependencies{Gate: state, Revoked: revoked, Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable})
			keep(operations)
			return publication.ClaimFunc(r.Claim), err
		},
		Store: r.HeldStore(), Codec: connectordesktop.Digest{}, Identity: r.Identity,
		Clock: r.SelectedClock, Timers: systemclock.System{}, NewID: envelope.NewID, Unavailable: workspacect.StoreUnavailable,
		PublicationUnknown: settingsdesktop.PublicationUnknown}
}

// Intents is the owner of the read intents over the root's publication.
func (r Root) Intents(root *publication.Service) (*intentsvc.Service, error) {
	return intentsvc.New(intentsvc.Dependencies{Effects: r.Effects, State: r.State, Root: publication.Borrow(root), Claim: r.Claim,
		Store: r.HeldStore(), Identity: r.Identity, Clock: accessrepo.Clock{}, Approvals: systemclock.System{},
		NewID: envelope.NewID, ValidID: envelope.ValidID, Unavailable: workspacect.StoreUnavailable, Issue: execution.Issue, Route: r.intentRoute})
}

// intentRoute selects the native route of one admission; Install publishes it
// inside the admission's commit.
func (r Root) intentRoute(current computerpeer.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computercapability.IntentRoute, error) {
	store := r.Store()
	route, err := connectordesktop.NewRoute(store, current, execution.Ceiling{Participant: participant, Approval: approval}, r.Native(), accessrepo.Clock{})
	if err != nil {
		return computercapability.IntentRoute{}, err
	}
	return computercapability.IntentRoute{Access: store, Issuer: execution.Borrow(route.Issuer), Clock: route.Clock, Install: func() { r.Route().Install(route) }}, nil
}

// Publisher publishes the owner's approval at root, with what source derives
// for Task from the request's saved facts.
func (r Root) Publisher(root *publication.Service, source taskpublication.Resolver) settingsdesktop.Publisher {
	identity := r.Identity()
	return settingsdesktop.Publisher{OwnerID: identity.OwnerID, ComputerID: identity.ComputerID, Root: root,
		Select: func(ctx context.Context, in wire.ComputerAuthorityPublishRequest, approval authority.Approval) (any, error) {
			return publicationpeer.Carry(ctx, taskpublication.Joined(source, identity.ProfileID), in.TaskCurrentSettings, approvalct.Project(approval))
		}}
}
