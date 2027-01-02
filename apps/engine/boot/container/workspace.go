package container

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	ownercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	rootcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
	computercapabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerapprovalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	browserpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/browse"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	taskcapabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskapprovalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// WriteOwner gives the writes of one root their owner, with this process's locks
// and identifiers.
func WriteOwner(base mutationcap.Deps, grant computercapabilityport.Operations, claims *claimcap.Capability) (*ownercap.Capability, error) {
	// Check the pointer before the claims port hides a missing claim set.
	if err := requireClaims(claims); err != nil {
		return nil, err
	}
	return ownercap.New(complete(ownercap.Deps{
		Root:   complete(base),
		Claim:  grant,
		Claims: claims,
		IDs:    connectorrpc.Operations{},
	}))
}

// requireClaims refuses a root without its claim set, as one never opened is.
func requireClaims(claims *claimcap.Capability) error {
	if err := assembly.Require(assembly.Part{
		Name:    "the root's claim set",
		Present: claims != nil,
	}); err != nil {
		return workspace.Unavailable()
	}
	return nil
}

// slotHandoff is the methods of the handoff for one connector slot, where the launch
// turned it on.
func slotHandoff(transfer func(taskcapabilityport.HandoffSlot) *handoffsvc.Service, parts *rootcap.Parts[map[string]envelope.Method], client task.Client) invocation.Group {
	return HandoffCalls(transfer(taskcapabilityport.HandoffSlot{
		Client: client,
		Access: slotAccess{
			parts:    parts,
			approval: taskapprovalpeer.New(computerapprovalpeer.New(parts.Route)),
			lent:     connectorcap.Lent{Owner: parts.Owner},
		},
	}))
}

// slotAccess is the handoff's access to one connector slot, over the owners of
// that slot.
type slotAccess struct {
	parts    *rootcap.Parts[map[string]envelope.Method]
	approval taskapprovalpeer.Client
	lent     connectorcap.Lent
}

func (s slotAccess) AdmitProject(ctx context.Context, project publication.AgentProject) (bool, error) {
	return s.approval.AdmitProject(ctx, project)
}

func (s slotAccess) LendRead(ctx context.Context) (*taskcapabilityport.HandoffLease, error) {
	deadline, current, err := s.parts.LendRead(ctx)
	if err != nil {
		return nil, err
	}
	return &taskcapabilityport.HandoffLease{
		Deadline: deadline,
		Current:  current,
	}, nil
}

func (s slotAccess) LendWrite(ctx context.Context) (*taskcapabilityport.HandoffLease, error) {
	deadline, current, err := s.parts.LendWrite(ctx)
	if err != nil {
		return nil, err
	}
	return &taskcapabilityport.HandoffLease{
		Deadline: deadline,
		Current:  current,
	}, nil
}

func (s slotAccess) Published(ctx context.Context) error {
	return s.lent.Published(ctx)
}

func (slotAccess) Stopped(call context.Context) func(context.Context) bool {
	return envelope.StopOf(call)
}

// supportOver is the support report over the connector's log and the settings
// owner, built when the methods are listed: the settings owner is composed
// after the connector.
func (o *computerOwners) supportOver(log computercapabilityport.RetainedLog) func() *evidencerpc.Server {
	return func() *evidencerpc.Server {
		return evidencerpc.New(evidencesvc.New(complete(evidencesvc.Deps{
			Log:      log,
			Settings: o.settings,
			Files:    evidencerepo.Repo{},
			Timers:   systemclock.System{},
		})))
	}
}

// BrowseCalls is the owner's look into an approved folder. Every launch has it, and a
// root without a publication refuses each call.
func BrowseCalls(folders *browsesvc.Service) invocation.Group {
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
	return workspacerpc.Typed{
		Read:      workspacerpc.Read(opened),
		List:      workspacerpc.List(opened),
		Search:    workspacerpc.Search(opened),
		Catalogue: workspacerpc.Catalogue(opened),
		Bootstrap: workspacerpc.Bootstrap(opened),
	}, nil
}
