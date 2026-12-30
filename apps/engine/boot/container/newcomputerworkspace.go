package container

import (
	"context"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/boot/bind"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	computerdelivery "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	ledgercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/dispatch"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/journal"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
	evidencecommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/evidence"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	childinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/child"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	selftestinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/selftest"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/netgex/rpc"
)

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

// compose builds the owner's one ledger and its self-test service: the
// self-test state first, which the ledger's rules read under its lock, then the
// ledger over its own lock and its root's claim set, then the service over its
// own view of that ledger.
func (o *writeOwner) compose(claim func(string) error, claims *claimcap.Capability) error {
	gate := func() selftestsvc.Gate { return &sync.Mutex{} }
	state, err := selftestsvc.NewState(gate)
	if err != nil {
		return err
	}
	o.Capability, err = ledgercap.New[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt](ledgercap.Dependencies{Gate: new(sync.Mutex), Claims: claims,
		Staging: ledgercap.Staging{Ready: o.Ready, Pending: state.Pending, Parent: state.Parent, Retire: state.Retire}}, claim)
	if err != nil {
		return err
	}
	view, err := o.Stages()
	if err != nil {
		return err
	}
	o.SelfTest, err = selftestsvc.New(selftestsvc.Dependencies{State: state, Ledger: view, Gate: gate, Collectors: func(original string) []string { return testplan.Collectors(original, envelope.ValidID) }, Valid: envelope.ValidID, AfterFunc: context.AfterFunc, Timers: systemclock.System{}})
	return err
}

// own is this owner, and for a runtime without one an owner of nothing, whose
// every surface refuses.
func (o *writeOwner) own() *writeOwner { return assembly.Optional(o) }

// Edits is the owner of the edits over this owner's ledger, approval and engine.
// A nil owner has one that refuses.
func (o *writeOwner) Edits() *computerdelivery.Edits {
	o = o.own()
	return computerdelivery.NewEdits(computerdelivery.EditDependencies{Ledger: o.Capability, Renew: o.Renew, Valid: envelope.ValidID,
		Sizes:  func() computerclient.MutationDigester { return o.Writes.Digester },
		Engine: func() computercapability.SettingsEngine { return o.Settings() }})
}

// Scratch is the self-test's view of this owner as it is now. A nil owner has
// the zero value and one without its root has no engines: both refuse.
func (o *writeOwner) Scratch() selftestsvc.Scratch {
	o = o.own()
	id, engines := o.Engines()
	return selftestsvc.Scratch{Service: o.SelfTest, Repository: o.Writes.Repository, Native: o.Writes.Scratch, Engines: engines,
		Identity: selftestsvc.Identity(id)}
}

// EditWriter is this owner as the edits of a connector of root write through it
// now: its ledger, whether it serves that root and its write owners. A nil owner
// has none of them.
func (o *writeOwner) EditWriter(root mutationsvc.RootID) mutationsvc.Writer {
	o = o.own()
	return mutationsvc.WriterOf(o.Capability, o.Serves(root), o.Writes)
}

// CommandWriter is this owner as the commands of a connector write through it
// now. A nil owner has none.
func (o *writeOwner) CommandWriter() processsvc.Writer {
	o = o.own()
	return processsvc.WriterOf(o.Capability, o.Writes.Repository)
}

// Joined reports that this owner serves exactly root.
func (o *writeOwner) Joined(root mutationsvc.RootID) bool { return o.own().Serves(root) }

// Retire freezes this owner for retirement; a runtime without one has nothing
// to retire.
func (o *writeOwner) Retire() error {
	return desktoplifetime.Owned(o, func(o *writeOwner) error {
		return o.Capability.Retire(context.Background(), o.retirement())
	})()
}

// Delivery composes pending edit delivery over this sole mutation owner, which
// the runtime exposes instead of the raw edit methods. A nil owner and one
// without its root hold no clock, and are refused.
func (o *writeOwner) Delivery(store computerdelivery.Store) (*computerdelivery.Capability, error) {
	o = o.own()
	id, clock := o.Held()
	return computerdelivery.New(computerdelivery.DeliveryDependencies{
		Identity: computerdelivery.IdentityOf(id),
		Gate:     new(sync.Mutex), ServiceGate: new(sync.Mutex),
		Store: store, Outcomes: o.Edits(), Clock: clock, NewID: envelope.NewID})
}

// retirement joins each shutdown step to this ledger.
func (o *writeOwner) retirement() selftestsvc.Retirement {
	return selftestsvc.Retirement{SelfTest: o.SelfTest}
}
func (o *writeOwner) StopSelfTest() error   { return o.retirement().StopSelfTest() }
func (o *writeOwner) JoinSelfTest() error   { return o.retirement().JoinSelfTest() }
func (o *writeOwner) JoinCollectors() error { return o.retirement().JoinCollectors() }

// handoffGroup is the methods of the handoff for one connector slot, where the launch
// turned it on.
func handoffGroup(handoff *handoffsvc.Run, parts *ConnectorParts) invocation.Group {
	return bind.Handoff(handoff.Over(capability.HandoffSlot{Project: approvalpeer.Project(approvalct.New(parts.Route.Issuer)), Read: parts.Route.LendRead, Published: connectorsvc.Lent{Owner: parts.Owner, Unavailable: workspacect.StoreUnavailable}.Published, Stopped: envelope.StopOf,
		Write: func(ctx context.Context) (time.Time, func(context.Context) error, error) {
			return parts.Route.Lend(ctx, authority.Write)
		}}))
}

// selfTest selects the current slot of connector for one self-test request of
// this root.
func (s *ComputerIngress) selfTest(connector *Connector) func(context.Context) (*selftestsvc.Slot, error) {
	return selftestsvc.Selection(sessionsvc.SelfTests(connector.Service),
		ConnectorSelfTest(s.held, s.root, connector, func() selftestsvc.Scratch { return s.mutations.Scratch() },
			func() bool { return s.mutations.Joined(mutationsvc.RootOf(s.root)) }, func() computercapability.ShellSelection { return s.processes }))
}

// SelfTestBoundary is what every self-test takes from outside the application.
func SelfTestBoundary() selftestsvc.Boundary {
	return selftestsvc.Boundary{Valid: envelope.ValidID, Gate: func() selftestsvc.Gate { return &sync.Mutex{} },
		Invalid: selftestinfra.Invalid, Unavailable: workspacect.StoreUnavailable, Failure: selftestinfra.Failure}
}

// ConnectorSelfTest is the self-test of a root over one slot of connector.
// Everything is read from the root when called.
func ConnectorSelfTest(held rootinfra.Root, root *publication.Service, connector *Connector, scratch func() selftestsvc.Scratch, joined func() bool,
	shell func() computercapability.ShellSelection) func(*sessionsvc.Slot[*ConnectorParts]) selftestsvc.Connector {
	return func(slot *sessionsvc.Slot[*ConnectorParts]) selftestsvc.Connector {
		port := connector.SlotPort(slot)
		confirm := connector.Confirm(slot)
		return selftestsvc.Connector{Boundary: SelfTestBoundary(), Slot: port, Confirm: confirm, Authority: connector.SettingsCurrent,
			Scratch:  scratch,
			Joined:   joined,
			Identity: selftestsvc.IdentityOf(held.Identity),
			Files:    mutationsvc.SelfTestSlot{Connector: connector.Writes, Slot: port},
			Commands: processsvc.SelfTest{Connector: connector.Runs, Slot: port, Confirm: confirm,
				Launch: func() computercapability.ShellSelection {
					return processsvc.SelectShell(shell(), processct.ServiceFailure)
				}},
			Checks: func() computercapability.SelfTestChecks {
				parts := slot.Attachment()
				return workspacesvc.SelfTest{Execution: port.Execution, Native: parts.Route.Workspace, Scratch: parts.Scratch,
					Call: selftestinfra.Calls(func() workspacerpc.Route { return workspacerpc.RouteOf(slot.Attachment().Route) })}
			}}
	}
}

// SelfTestSelection selects the slot of one self-test request from the self-test
// that current gives then.
func SelfTestSelection(current func() func(context.Context) (*selftestsvc.Slot, error)) func(context.Context) (*selftestsvc.Slot, error) {
	return func(ctx context.Context) (*selftestsvc.Slot, error) { return current()(ctx) }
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

// SupportReport is the role of the one-shot report, for a computer whose core
// does not run: it opens no log, no settings and no state.
func SupportReport() evidencecommand.Dependencies {
	publisher := evidencesvc.New(evidencesvc.Dependencies{Log: evidencesvc.Unread{}, Settings: evidencesvc.Unread{},
		Files: evidencerepo.File{}, Timers: systemclock.System{}})
	return evidencecommand.Dependencies{Export: evidencerpc.Export(publisher)}
}

// ComputerHost is the service of an engine without a desktop, which starts this
// binary as its child under the build that runs it.
func ComputerHost(buildID string) *run.Service {
	return run.New(run.Dependencies{Engines: childinfra.Entry{BuildID: buildID}, Programs: tunnelinfra.Programs{}, Timers: systemclock.System{}, Now: time.Now})
}

// ComputerServer is the role of the command that serves the Computer tools to a
// client of the Model Context Protocol.
func ComputerServer() (*dispatch.Service, error) {
	clock, ids := systemclock.System{}, connectorinfra.IDs{}
	journals := journal.New(journal.Dependencies{IDs: ids, Timers: clock, Clock: clock, WithTimeout: context.WithTimeout})
	tools := registry.New(registry.Dependencies{Shapes: connectorinfra.Shapes{}, IDs: ids, Timers: clock, Clock: clock, Journals: journals})
	return dispatch.New(dispatch.Dependencies{Entry: connectorinfra.Entry{Timers: clock}, Tools: tools, Timers: clock, WithTimeout: context.WithTimeout})
}

// supportOver is the support report over the connector's log and the settings
// owner, built when the methods are listed: the settings owner is composed
// after the connector.
func (o *owners) supportOver(log *auditsvc.Service) func() *evidencerpc.Server {
	return func() *evidencerpc.Server {
		return evidencerpc.New(evidencesvc.New(evidencesvc.Dependencies{Log: auditsvc.Evidence{Log: log},
			Settings: settingssvc.Evidence{Settings: o.settings}, Files: evidencerepo.File{}, Timers: systemclock.System{}}))
	}
}
