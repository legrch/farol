package container

import (
	"context"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	browserpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/browse"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	taskport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// WriteOwner gives the writes of one root their owner, with this process's locks
// and identifiers.
func WriteOwner(base mutation.Deps, grant func(string) error, claims *claim.Capability) (*owner.Capability, error) {
	base.Gate = func() gate.Gate { return &sync.Mutex{} }
	return owner.New(owner.Deps{Root: base, Claim: grant, Claims: claims, Valid: envelope.ValidID, NewID: envelope.NewID})
}

// handoffGroup is the methods of the handoff for one connector slot, where the launch
// turned it on.
func handoffGroup(transfer func(taskport.HandoffSlot) *handoff.Service, parts *root.Parts[map[string]envelope.Method]) invocation.Group {
	return HandoffCalls(transfer(taskport.HandoffSlot{Project: approvalpeer.Project(approval.New(parts.Route)), Read: parts.LendRead, Published: connector.Lent{Owner: parts.Owner, Unavailable: workspace.Unavailable}.Published, Stopped: envelope.StopOf,
		Write: func(ctx context.Context) (time.Time, func(context.Context) error, error) {
			return parts.Route.Lend(ctx, authority.Write)
		}}))
}

// supportOver is the support report over the connector's log and the settings
// owner, built when the methods are listed: the settings owner is composed
// after the connector.
func (o *computerOwners) supportOver(log computerport.RetainedLog) func() *evidencerpc.Server {
	return func() *evidencerpc.Server {
		return evidencerpc.New(evidence.New(evidence.Deps{Log: log,
			Settings: o.settings, Files: evidencerepo.Repo{}, Timers: systemclock.System{}}))
	}
}

// BrowseCalls is the owner's look into an approved folder. Every launch has it, and a
// root without a publication refuses each call.
func BrowseCalls(folders *browse.Service) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { browserpc.New(folders).Register(server) },
		Procedures: []string{computerv1connect.BrowseServiceListSettingsProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{browserpc.Methods(opened)}
		},
	}
}

// TypedCalls builds the registry of the typed contracts, which has no
// listener, and opens the listed procedures for the desktop. A procedure that is
// registered and not listed here is served nowhere. An interceptor given to the
// server runs once around each call.
func TypedCalls() (workspacerpc.Typed, error) {
	server := connect.NewServer()
	workspacerpc.New().Register(server)
	opened, err := rpc.Bind(server, workspacerpc.OuterName,
		computerv1connect.WorkspaceServiceReadProcedure,
		computerv1connect.WorkspaceServiceListProcedure,
		computerv1connect.WorkspaceServiceSearchProcedure,
		computerv1connect.WorkspaceServiceCatalogueProcedure,
		computerv1connect.WorkspaceServiceBootstrapProcedure,
	)
	if err != nil {
		return workspacerpc.Typed{}, err
	}
	return workspacerpc.Typed{Read: workspacerpc.Read(opened), List: workspacerpc.List(opened), Search: workspacerpc.Search(opened),
		Catalogue: workspacerpc.Catalogue(opened), Bootstrap: workspacerpc.Bootstrap(opened)}, nil
}
