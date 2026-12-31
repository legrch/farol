package container

import (
	"context"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/boot/bind"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	computerdelivery "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	editcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/edit"
	ledgercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/netgex/rpc"
)

// writeOwner composes a qualified exclusive journal/native owner of one root. Its
// bounded operation ledger also owns prepared external connector attempts;
// closing a connector must not discard their uncertainty or retirement fences.
// It never provisions/migrates storage or translates legacy Settings Task IDs.
// NativeRuntime owns this journal only in a qualified version 2 profile. The
// host route and legacy writer cutover have separate acceptance gates.
type writeOwner struct {
	mutationsvc.Root
	// The one ledger owns the records, their admission state and the one
	// ledger lock.
	*ledgercap.Capability[*mutationsvc.Attempt, *commandcap.Attempt]
}

// WriteOwner joins the root to one ledger after checking the required engines.
func WriteOwner(root mutationsvc.Root, claim func(string) error, claims *claimcap.Capability) (*writeOwner, error) {
	root.Gate = func() mutationsvc.Gate { return &sync.Mutex{} }
	if err := root.Complete(envelope.ValidID); err != nil {
		return nil, connectorrpc.CompositionFailure(err)
	}
	o := &writeOwner{Root: root}
	if err := o.compose(claim, claims); err != nil {
		return nil, connectorrpc.CompositionFailure(err)
	}
	return o, nil
}

// compose builds the owner's one ledger over its own lock and its root's claim
// set.
func (o *writeOwner) compose(claim func(string) error, claims *claimcap.Capability) (err error) {
	o.Capability, err = ledgercap.New[*mutationsvc.Attempt, *commandcap.Attempt](ledgercap.Dependencies{Gate: new(sync.Mutex), Claims: claims,
		Ready: o.Ready}, claim)
	return err
}

// own is this owner, and for a runtime without one an owner of nothing, whose
// every surface refuses.
func (o *writeOwner) own() *writeOwner { return assembly.Optional(o) }

// Edits is the owner of the edits over this owner's ledger, approval and engine.
// A nil owner has one that refuses.
func (o *writeOwner) Edits() *editcap.Capability {
	o = o.own()
	return editcap.New(editcap.Dependencies{Ledger: o.Capability, Renew: o.Renew, Valid: envelope.ValidID,
		Sizes:  func() computerclient.MutationDigester { return o.Writes.Digester },
		Engine: func() computercapability.SettingsEngine { return o.engine() }})
}

// EditWriter is this owner as the edits of a connector of root write through it
// now: its ledger, whether it serves that root and its write owners. A nil owner
// has none of them.
func (o *writeOwner) EditWriter(root mutationsvc.RootID) mutationsvc.Writer {
	o = o.own()
	return mutationsvc.WriterOf(o.Capability, o.Serves(root), o.engine(), o.Writes.Digester)
}

// engine is the engine of one edit over this owner's root as it is now.
func (o *writeOwner) engine() *mutationcap.Capability {
	return mutationcap.New(mutationcap.Dependencies{Writes: o.Writes, Gate: func() mutationcap.Gate { return o.Gate() }, Identity: o.Identity,
		Authority: o.Authority, Clock: o.Clock, Fallback: o.Fallback})
}

// CommandWriter is this owner as the commands of a connector write through it
// now. A nil owner has none.
func (o *writeOwner) CommandWriter() commandcap.Writer {
	o = o.own()
	return commandcap.WriterOf(o.Capability, o.Writes.Repository)
}

// Joined reports that this owner serves exactly root.
func (o *writeOwner) Joined(root mutationsvc.RootID) bool { return o.own().Serves(root) }

// Retire freezes this owner for retirement; a runtime without one has nothing
// to retire.
func (o *writeOwner) Retire() error {
	return desktoplifetime.Owned(o, func(o *writeOwner) error {
		return o.Capability.Retire(context.Background())
	})()
}

// Delivery composes pending edit delivery over this sole mutation owner, which
// the runtime exposes instead of the raw edit methods. An edit is dispatched
// under publication. A nil owner and one without its root hold no clock, and
// are refused.
func (o *writeOwner) Delivery(store computerrepo.DeliveryStore, publication computercapability.FolderPublication) (*computerdelivery.Capability, error) {
	o = o.own()
	id, clock := o.Held()
	return computerdelivery.New(computerdelivery.DeliveryDependencies{
		Identity: deliverydomain.IdentityOf(id),
		Gate:     new(sync.Mutex),
		Store:    store, Outcomes: o.Edits(), Publication: publication, Clock: clock, NewID: envelope.NewID})
}

// handoffGroup is the methods of the handoff for one connector slot, where the launch
// turned it on.
func handoffGroup(handoff *handoffsvc.Run, parts *ConnectorParts) invocation.Group {
	return bind.Handoff(handoff.Over(capability.HandoffSlot{Project: approvalpeer.Project(approvalct.New(parts.Route)), Read: parts.LendRead, Published: connectorcap.Lent{Owner: parts.Owner, Unavailable: workspacedomain.Unavailable}.Published, Stopped: envelope.StopOf,
		Write: func(ctx context.Context) (time.Time, func(context.Context) error, error) {
			return parts.Route.Lend(ctx, authority.Write)
		}}))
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

// supportOver is the support report over the connector's log and the settings
// owner, built when the methods are listed: the settings owner is composed
// after the connector.
func (o *computerOwners) supportOver(log computercapability.RetainedLog) func() *evidencerpc.Server {
	return func() *evidencerpc.Server {
		return evidencerpc.New(evidencesvc.New(evidencesvc.Dependencies{Log: log,
			Settings: settingssvc.Evidence{Settings: o.settings}, Files: evidencerepo.File{}, Timers: systemclock.System{}}))
	}
}
