package container

import (
	"context"
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	processcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	computercapabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	connectionrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connection"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	mutationrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/mutation"
	ownerrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/owner"
	processrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/process"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	taskport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/netgex/rpc"
)

// What the services answer the session for the slot of a root.
type (
	connectorPublications struct {
		publication.Session[*root.Parts[map[string]envelope.Method]]
	}
	connectorOwners struct {
		connectorcap.Session[*root.Parts[map[string]envelope.Method]]
	}
)

// lateConfirmations is the settings owner as the connector tells it of a call of
// ChatGPT: that one is composed after the connector. Until it is there, a nil one
// records nothing.
type lateConfirmations struct{ *settings.Capability }

// Connector implements the ports of the one connector session of a backend
// lifetime over one root. The session capability is the only writer of the slot.
type Connector struct {
	*root.Capability[map[string]envelope.Method]
	connectorPublications
	connectorOwners
	// Service is the session of the one slot.
	Service *session.Capability[*root.Parts[map[string]envelope.Method]]
	// confirmations records that ChatGPT called over a slot's socket.
	confirmations lateConfirmations
	// Lifetime is the backend lifetime and Cancel ends it.
	Lifetime context.Context
	Cancel   context.CancelFunc
	Native   func() client.Files
	Journal  computercapabilityport.ConnectorJournal
	Clock    clock.Clock
	Dial     func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (client.ConnectorTransport, error)
	// AuditFilter is selected by trusted composition only; nil makes audit
	// text unavailable.
	AuditFilter output.Filter
	// Observe selects the physical workspace observer of one original seal.
	Observe func(process.Seal) (client.ObservationWorkspace, error)
	// Log is the root's operations log: on the host pipe, and to the process
	// attached to a slot under that slot's path authority.
	Log audit.Pipes

	// root is the publication state of the root and claims consumes one
	// ingress operation ID in its one claim set.
	root     *publication.Capability
	claims   func(string) error
	identify func() client.ConnectorIdentity
	// status is the Access Store's current approval generation.
	status func(context.Context) (uint64, bool, error)
	// edits and commands are the root's mutation owner as it is now, and shell
	// the selected shell producer, nil when none was composed.
	edits        func() write.Writer
	commands     func() command.Writer
	shell        func() computercapabilityport.ShellSelection
	shellRefusal domain.NativeRefusalReason
	handoff      func(taskport.HandoffSlot) *handoff.Service
	typed        workspacerpc.Typed
	auditSlots   chan struct{}
}

// connector is the one connector of this root. The late parts are read from the
// root when called.
func (s *ComputerIngress) connector(ctx context.Context, buildID string, journal computercapabilityport.ConnectorJournal, now clock.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (client.ConnectorTransport, error), originalStop repo.OriginalStopValidator, restriction repo.StopRestriction) (*Connector, error) {
	return ComputerConnector(ctx, s.held, s.root, s.typed,
		func() write.Writer { return s.mutations.EditWriter(mutationcap.RootOf(s.root)) },
		func() command.Writer { return s.mutations.CommandWriter() },
		func() computercapabilityport.ShellSelection { return s.processes },
		func(slot taskport.HandoffSlot) *handoff.Service {
			return handoff.New(s.handoff.For(slot))
		}, buildID, journal, now, systemclock.System{}, start, originalStop, restriction)
}

// ComputerConnector composes the one connector of a root and its one session.
// Its admission is constructed here, once per backend lifetime. edits, commands,
// shell and handoff answer with what the root has when the connector is
// called. A nil originalStop or restriction refuses the Close that needs it.
func ComputerConnector(ctx context.Context, held access.Root, base *publication.Capability, typed workspacerpc.Typed,

	edits func() write.Writer, commands func() command.Writer, outer func() computercapabilityport.ShellSelection,
	transfer func(taskport.HandoffSlot) *handoff.Service,
	buildID string, journal computercapabilityport.ConnectorJournal, now clock.Clock, timers client.Timers, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (client.ConnectorTransport, error),
	originalStop repo.OriginalStopValidator, restriction repo.StopRestriction) (*Connector, error) {
	lifetime, cancel := context.WithCancel(ctx)
	c := &Connector{Lifetime: lifetime, Cancel: cancel, Native: held.Native, Journal: journal, Clock: now, Dial: start,
		AuditFilter: processclient.NewScalarFilter(), Observe: processsvc.ObserveOver(processclient.NewObservationWorkspace),
		root: base, claims: held.Claim, identify: session.IdentityOf(func() string { return buildID }, held.Identity),
		status: held.SessionStatus,
		edits:  edits, commands: commands, shell: outer, shellRefusal: domain.RefusalAdmissionPolicy, handoff: transfer, typed: typed, auditSlots: make(chan struct{}, 2),
		connectorPublications: connectorPublications{publication.Session[*root.Parts[map[string]envelope.Method]]{Publications: base, Authority: base.Approval,
			Slot: func(p *root.Parts[map[string]envelope.Method]) *publication.Renewals { return &p.Renewals }}},
		connectorOwners: connectorOwners{connectorcap.Session[*root.Parts[map[string]envelope.Method]]{Owner: func(p *root.Parts[map[string]envelope.Method]) *connectorcap.Capability { return p.Owner }, Unavailable: workspace.Unavailable}}}
	c.Capability = root.New(root.Deps[map[string]envelope.Method]{Publications: base, Lifetime: lifetime,
		Journal: func() computercapabilityport.ConnectorJournal { return c.Journal }, Clock: func() clock.Clock { return c.Clock },
		Claim: func(operation string) error { return c.claims(operation) }, Edits: edits,
		Gate:        func() publication.Gate { return &sync.Mutex{} },
		Sessions:    func() *session.Capability[*root.Parts[map[string]envelope.Method]] { return c.Service },
		WithTimeout: context.WithTimeout})
	var err error
	c.Service, err = session.New(session.Deps[*root.Parts[map[string]envelope.Method]]{Client: identity.ChatGPT, Policy: connector.LaunchPolicy,
		Lifetime: c.Lifetime, Cancel: c.Cancel, Admission: admission.New(), Clock: c.Clock,
		Timers: timers, Root: c, OriginalStop: originalStop, Restriction: restriction, Unavailable: workspace.Unavailable,
		Settings: c, Gate: c, Home: c.Edits(), IDs: connectorrpc.IDs{}, Codec: connectorclient.Codec{LifecycleRoot: profile.ValidPath},
		Parts: c, Journal: c, Observer: c, Verifier: c, Confirmations: &c.confirmations})
	if err != nil {
		c.Cancel()
		return nil, err
	}
	return c, nil
}

// Edits are the attempts of the edits over this root, and the home of its
// session. Without a writer it has none.
func (c *Connector) Edits() *write.Capability {
	return write.New(write.Deps{Writer: c.edits, Identity: c.identify,
		Shell: func() (computercapabilityport.ShellSelection, domain.NativeRefusalReason) {
			return c.shell(), c.shellRefusal
		}})
}

// Commands are the attempts of the commands over this root. Without a writer it
// has none.
func (c *Connector) Commands() *command.Capability {
	return command.New(command.Deps{Writer: c.commands, Identity: c.identify,
		Clock: func() clock.Clock { return c.Clock }, Timers: systemclock.System{}, Lifetime: c.Lifetime,
		Filter: c.AuditFilter, Codec: connectorclient.AuditCodec{}, Slots: c.auditSlots, Valid: envelope.ValidID,
		Retirement: mutationrpc.ProcessRetirement})
}

// Writes and Runs are the operations of the edits and of the commands over the
// root as it is when they are asked for.
func (c *Connector) Writes() *mutation.Service {
	return mutation.New(mutation.Deps{Writes: c.Edits(), Identity: c.identify,
		Engine:   func() computercapabilityport.MutationEngine { return c.edits().Engine },
		Digester: func() client.MutationDigester { return c.edits().Digester },
		Clock:    func() clock.Clock { return c.Clock }, Valid: envelope.ValidID, Unavailable: workspace.Unavailable})
}

func (c *Connector) Runs() *processsvc.Service {
	return processsvc.New(processsvc.Deps{Commands: c.Commands(),
		Engine: processcap.New(processcap.Deps{Gate: func() gate.Gate { return &sync.Mutex{} },
			Clock: func() clock.Clock { return c.Clock }}),
		Identity: c.identify, Claim: c.claims, Observe: c.Observe, Filter: c.AuditFilter,
		Timers: systemclock.System{}, Slots: c.auditSlots, Valid: envelope.ValidID})
}

// Shutdown settles the slot within its bound and ends the lifetime.
func (c *Connector) Shutdown() error {
	return c.Capability.Shutdown(c.Log.Close)
}

// Stopped records, after every other owner closed, how the core's stop ended:
// closed is what the close of those owners answered.
func (c *Connector) Stopped(closed error) {
	c.Log.Retired(closed)
}

// Methods are the host-pipe methods of the operations log.
func (c *Connector) Methods() map[string]envelope.Method {
	return c.Log.HostMethods()
}

// Route builds the slot's execution route and socket methods. The handlers are
// bound to the slot.
func (c *Connector) Route(parts *root.Parts[map[string]envelope.Method], slot *session.Slot[*root.Parts[map[string]envelope.Method]], ceiling connector.ExecutionCeiling) error {
	native := c.Native()
	route, err := execution.NewRoute(c.Journal, parts.Owner, ceiling, native, c.Clock)
	if err != nil {
		return err
	}
	parts.Route = route
	id := c.identify()
	service := workspacesvc.New(workspacesvc.Deps{Clock: c.Clock, Route: func() (computercapabilityport.ReadRoute, error) { return route, nil }})
	calls := workspacerpc.Serve(service)
	served, authorize := calls.Methods(workspacerpc.Peer(id.ProfileID, id.BackendGeneration), c.typed, true), calls.Authorize
	renewal := &publication.Renewal{Owner: parts.Owner, Publication: slot.Publication(), Host: slot.Host(), Seal: ceiling}
	route.BeforeAdmission = publication.For(c.root, renewal).BeforeAdmission
	methods, err := connectorrpc.SocketMethods{
		Workspace:    func() (map[string]envelope.Method, error) { return served, nil },
		Verification: func() (map[string]envelope.Method, error) { return SlotConnectorCalls(c.Service, slot) },
		Reads: func() (map[string]envelope.Method, error) {
			return invocation.Open(slotHandoff(c.handoff, parts, taskClient(slot.Host().Client)))
		},
		Editing: func() bool { return c.edits().Editing() },
		Edits: func() (map[string]envelope.Method, error) {
			return SlotMutationCalls(c.Writes, c.SlotPort(slot), c.Confirm(slot))
		},
		Selected: func() (computercapabilityport.ShellSelection, connectorrpc.MethodGroup) {
			selected := shell.ForGrant(ceiling.Participant.Grant.Commands, c.shell, c.Lifetime, c.Clock)
			return selected, func() (map[string]envelope.Method, error) {
				return SlotProcessCalls(c.Runs, c.SlotPort(slot), c.Confirm(slot), selected)
			}
		},
		Log: func() (map[string]envelope.Method, error) { return c.Log.SocketFor(slot.Host().Client, authorize), nil },
	}.Merge()
	if err != nil {
		return err
	}
	parts.Methods, parts.Built = methods, renewal
	return nil
}

// Start starts the slot's endpoint with its socket methods.
func (c *Connector) Start(lifetime context.Context, parts *root.Parts[map[string]envelope.Method], binding identity.Binding) (client.ConnectorTransport, error) {
	return c.Dial(lifetime, connectorclient.BindingToWire(binding), parts.Methods)
}

// ConnectionCalls is the connector's life, where this launch has its owner. An answer
// with the settings carries what state reads. The claim spends a command's
// operation ID. A desktop that is gone abandons what a start waits for.
func ConnectionCalls(linked *connection.Capability, state func(context.Context) (*computerv1.SettingsState, error),
	claim func(string) error) invocation.Group {
	abandon := func() { linked.Abandon(context.Background()) }
	return invocation.Group{
		Register: func(server *connect.Server) { connectionrpc.New(linked, state).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectionServiceStartProcedure,
			computerv1connect.ConnectionServiceStopProcedure,
			computerv1connect.ConnectionServiceConnectProcedure,
			computerv1connect.ConnectionServiceSignalProcedure,
			computerv1connect.ConnectionServiceResumeProcedure,
			computerv1connect.ConnectionServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(linked != nil, func() map[string]envelope.Method { return connectionrpc.Methods(opened, claim, abandon) })}
		},
	}
}

// ConnectorCalls is the session of the connector as the desktop observes it over
// whatever slot is current, in a launch that has a connector.
func ConnectorCalls[A any](attached *session.Capability[A]) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { connectorrpc.New(attached, nil).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectorServiceHealthProcedure,
			computerv1connect.ConnectorServicePollingProcedure,
			computerv1connect.ConnectorServiceObserveVerificationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(attached != nil, func() map[string]envelope.Method { return connectorrpc.Methods(opened) })}
		},
	}
}

// SlotConnectorCalls opens the verification of one connector slot on a registry of its
// own, which lives as long as the slot.
func SlotConnectorCalls[A any](attached *session.Capability[A], slot session.SlotHandle) (map[string]envelope.Method, error) {
	return invocation.Open(invocation.Group{
		Register: func(server *connect.Server) { connectorrpc.New(attached, slot).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectorServiceObserveVerificationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{connectorrpc.Methods(opened)}
		},
	})
}

// MutationCalls is the writes of one connector slot.
func MutationCalls(commands func() *mutation.Service, slot computercapabilityport.Slot, check func(context.Context, identity.Execution) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { mutationrpc.New(commands, slot, check).Register(server) },
		Procedures: []string{
			computerv1connect.MutationServiceWriteProcedure,
			computerv1connect.MutationServiceEditProcedure,
			computerv1connect.MutationServiceRemoveProcedure,
			computerv1connect.MutationServiceReadProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{mutationrpc.Methods(opened)}
		},
	}
}

// SlotMutationCalls opens the writes of one slot on a registry of their own, which
// lives as long as the slot.
func SlotMutationCalls(commands func() *mutation.Service, slot computercapabilityport.Slot, check func(context.Context, identity.Execution) error) (map[string]envelope.Method, error) {
	return invocation.Open(MutationCalls(commands, slot, check))
}

// ProcessCalls is the commands of one connector slot over its selected shell.
func ProcessCalls(commands func() *processsvc.Service, slot computercapabilityport.Slot, check func(context.Context, identity.Execution) error, selected computercapabilityport.ShellSelection) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { processrpc.New(commands, slot, check, selected).Register(server) },
		Procedures: []string{
			computerv1connect.ProcessServiceStartProcedure,
			computerv1connect.ProcessServiceReadProcedure,
			computerv1connect.ProcessServiceInputProcedure,
			computerv1connect.ProcessServiceListProcedure,
			computerv1connect.ProcessServiceCancelProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{processrpc.Methods(opened)}
		},
	}
}

// SlotProcessCalls opens the commands of one slot on a registry of their own, which
// lives as long as the slot.
func SlotProcessCalls(commands func() *processsvc.Service, slot computercapabilityport.Slot, check func(context.Context, identity.Execution) error, selected computercapabilityport.ShellSelection) (map[string]envelope.Method, error) {
	return invocation.Open(ProcessCalls(commands, slot, check, selected))
}

// OwnedCommandCalls opens the desktop owner's commands over the root ledger.
func OwnedCommandCalls(c *Connector) invocation.Group {
	commands := owner.New(owner.Deps{Commands: c.Commands(), Valid: envelope.ValidID, WithTimeout: context.WithTimeout})
	return invocation.Group{
		Register:   func(server *connect.Server) { ownerrpc.New(commands).Register(server) },
		Procedures: []string{computerv1connect.OwnerServiceListProcedure, computerv1connect.OwnerServiceStopProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{ownerrpc.Methods(opened)}
		},
	}
}
