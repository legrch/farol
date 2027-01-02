package container

import (
	"context"
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	admissioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/admission"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	processcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/process"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	rootcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	computercapabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	ownersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	connectionrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connection"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	mutationrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/mutation"
	ownerrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/owner"
	processrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/process"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	taskcapabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

type (
	connectorPublications struct {
		publicationcap.Session[*rootcap.Parts[map[string]envelope.Method]]
	}
	connectorOwners struct {
		connectorcap.Session[*rootcap.Parts[map[string]envelope.Method]]
	}
)

// Connector binds one client's session, dialer and root facade.
type Connector struct {
	*ConnectorParts
	*rootcap.Capability[map[string]envelope.Method]
	connectorPublications
	connectorOwners
	Service  *sessioncap.Capability[*rootcap.Parts[map[string]envelope.Method]]
	Lifetime context.Context
	Cancel   context.CancelFunc
	// Observe selects the physical workspace observer of one original seal.
	Observe func(process.Seal) (clientport.ObservationWorkspace, error)
	Dial    func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (clientport.ConnectorTransport, error)
}

// ConnectorParts are shared by every slot of one backend.
type ConnectorParts struct {
	backend desktoplifetime.Lifetime
	Native  func() clientport.Files
	Journal computercapabilityport.ConnectorJournal
	Clock   clock.Clock
	timers  clientport.Timers
	// AuditFilter comes from trusted composition. Nil withholds all text.
	AuditFilter output.Filter
	// Log serves both the desktop and each authorized socket.
	Log auditrpc.Pipes

	root     *publicationcap.Capability
	claims   func(string) error
	identify func() clientport.ConnectorIdentity
	// status is the Access Store's current approval generation.
	status func(context.Context) (uint64, bool, error)
	// The writers and the shell are read when called.
	edits        func() writecap.Writer
	commands     func() commandcap.Writer
	commandOnce  sync.Once
	owner        *commandcap.Capability
	shell        func() computercapabilityport.ShellSelection
	shellRefusal domain.NativeRefusalReason
	handoff      func(taskcapabilityport.HandoffSlot) *handoffsvc.Service
	typed        workspacerpc.Typed
	auditSlots   chan struct{}
}

// Backend ends with the engine and supplies the log and process collectors.
func (c *ConnectorParts) Backend() context.Context {
	return c.backend.Context()
}

// connectorParts reads the late owners of the ingress when called.
func (s *ComputerIngress) connectorParts(ctx context.Context, buildID string, journal computercapabilityport.ConnectorJournal, now clock.Clock) *ConnectorParts {
	return NewConnectorShared(ctx, s.held, s.root, s.typed,
		func() writecap.Writer { return s.mutations.EditWriter(mutationcap.RootOf(s.root)) },
		func() commandcap.Writer { return s.mutations.CommandWriter() },
		func() computercapabilityport.ShellSelection { return s.processes },
		func(slot taskcapabilityport.HandoffSlot) *handoffsvc.Service {
			return handoffsvc.New(s.handoff.For(slot))
		}, buildID, journal, now, systemclock.System{})
}

// NewConnectorShared binds the backend's writers late, as the ingress gains them.
func NewConnectorShared(ctx context.Context, held accessrepo.Root, base *publicationcap.Capability, typed workspacerpc.Typed,
	edits func() writecap.Writer, commands func() commandcap.Writer, outer func() computercapabilityport.ShellSelection,
	transfer func(taskcapabilityport.HandoffSlot) *handoffsvc.Service,
	buildID string, journal computercapabilityport.ConnectorJournal, now clock.Clock, timers clientport.Timers) *ConnectorParts {
	return &ConnectorParts{
		backend:      desktoplifetime.NewLifetime(ctx),
		Native:       held.Native,
		Journal:      journal,
		Clock:        now,
		timers:       timers,
		AuditFilter:  processclient.NewScalarFilter(),
		root:         base,
		claims:       held.Claim,
		identify:     sessioncap.IdentityOf(func() string { return buildID }, held.Identity),
		status:       held.SessionStatus,
		edits:        edits,
		commands:     commands,
		shell:        outer,
		shellRefusal: domain.RefusalAdmissionPolicy,
		handoff:      transfer,
		typed:        typed,
		auditSlots:   make(chan struct{}, 2),
	}
}

type slotDeps struct {
	client        identity.Client
	policy        func(authority.Approval, bool, bool) (authority.Policy, authority.Ownership)
	confirmations computercapabilityport.ConnectorConfirmations
	originalStop  repoport.OriginalStopValidator
	restriction   repoport.StopRestriction
	dial          func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (clientport.ConnectorTransport, error)
}

// SlotDeps binds the trusted client and its optional ports before admission.
func SlotDeps(id identity.Client, policy func(authority.Approval, bool, bool) (authority.Policy, authority.Ownership),
	confirmations computercapabilityport.ConnectorConfirmations, original repoport.OriginalStopValidator, restriction repoport.StopRestriction,
	dial func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (clientport.ConnectorTransport, error)) slotDeps {
	return slotDeps{id, policy, confirmations, original, restriction, dial}
}

// NewConnectorSlot gives one client its own admission, session and renewals.
func NewConnectorSlot(shared *ConnectorParts, deps slotDeps) (*Connector, error) {
	lifetime, cancel := context.WithCancel(shared.Backend())
	base := shared.root
	c := &Connector{
		ConnectorParts: shared,
		Lifetime:       lifetime,
		Cancel:         cancel,
		Dial:           deps.dial,
		Observe:        processsvc.ObserveOver(processclient.NewObservationWorkspace),
		connectorPublications: connectorPublications{publicationcap.Session[*rootcap.Parts[map[string]envelope.Method]]{
			Publications: base,
			Authority:    base.Approval,
			Slot:         func(p *rootcap.Parts[map[string]envelope.Method]) *publicationcap.Renewals { return &p.Renewals },
		}},
		connectorOwners: connectorOwners{connectorcap.Session[*rootcap.Parts[map[string]envelope.Method]]{
			Owner:       func(p *rootcap.Parts[map[string]envelope.Method]) *connectorcap.Capability { return p.Owner },
			Unavailable: workspace.Unavailable,
		}},
	}
	c.Capability = rootcap.New(rootcap.Deps[map[string]envelope.Method]{
		Publications: base,
		Lifetime:     lifetime,
		Journal:      func() computercapabilityport.ConnectorJournal { return c.Journal },
		Clock:        func() clock.Clock { return c.Clock },
		Claim:        func(operation string) error { return c.claims(operation) },
		Edits:        c.edits,
		Gate:         func() publicationcap.Gate { return &sync.Mutex{} },
		Sessions:     func() *sessioncap.Capability[*rootcap.Parts[map[string]envelope.Method]] { return c.Service },
		WithTimeout:  context.WithTimeout,
	})
	var err error
	c.Service, err = sessioncap.New(sessioncap.Deps[*rootcap.Parts[map[string]envelope.Method]]{
		Client:        deps.client,
		Policy:        deps.policy,
		Lifetime:      c.Lifetime,
		Cancel:        c.Cancel,
		Admission:     admissioncap.New(),
		Clock:         c.Clock,
		Timers:        c.timers,
		Root:          c,
		OriginalStop:  deps.originalStop,
		Restriction:   deps.restriction,
		Unavailable:   workspace.Unavailable,
		Settings:      c,
		Gate:          c,
		Home:          c.Edits(),
		IDs:           connectorrpc.IDs{},
		Codec:         connectorclient.Codec{LifecycleRoot: profile.ValidPath},
		Parts:         c,
		Journal:       c,
		Observer:      c,
		Verifier:      c,
		Confirmations: deps.confirmations,
	})
	if err != nil {
		c.Cancel()
		return nil, err
	}
	return c, nil
}

// Edits binds the late writer and shell selection for this root.
func (c *ConnectorParts) Edits() *writecap.Capability {
	return writecap.New(writecap.Deps{
		Writer:   c.edits,
		Identity: c.identify,
		Shell: func() (computercapabilityport.ShellSelection, domain.NativeRefusalReason) {
			return c.shell(), c.shellRefusal
		},
	})
}

// Commands binds the root ledger once for the log, the desktop and every slot.
func (c *ConnectorParts) Commands() *commandcap.Capability {
	c.commandOnce.Do(func() {
		c.owner = commandcap.New(commandcap.Deps{
			Writer:     c.commands,
			Identity:   c.identify,
			Clock:      func() clock.Clock { return c.Clock },
			Timers:     systemclock.System{},
			Lifetime:   c.Backend(),
			Filter:     c.AuditFilter,
			Codec:      connectorclient.AuditCodec{},
			Slots:      c.auditSlots,
			Valid:      envelope.ValidID,
			Retirement: mutationrpc.ProcessRetirement,
		})
	})
	return c.owner
}

// Writes reads the mutation owner when called.
func (c *ConnectorParts) Writes() *mutationsvc.Service {
	return mutationsvc.New(mutationsvc.Deps{
		Writes:      c.Edits(),
		Identity:    c.identify,
		Engine:      func() computercapabilityport.MutationEngine { return c.edits().Engine },
		Digester:    func() clientport.MutationDigester { return c.edits().Digester },
		Clock:       func() clock.Clock { return c.Clock },
		Valid:       envelope.ValidID,
		Unavailable: workspace.Unavailable,
	})
}

// Runs uses the shared collector and the observation port of this slot.
func (c *Connector) Runs() *processsvc.Service {
	return processsvc.New(processsvc.Deps{
		Commands: c.Commands(),
		Engine: processcap.New(processcap.Deps{Gate: func() gate.Gate { return &sync.Mutex{} },
			Clock: func() clock.Clock { return c.Clock }}),
		Identity: c.identify,
		Claim:    c.claims,
		Observe:  c.Observe,
		Filter:   c.AuditFilter,
		Timers:   systemclock.System{},
		Slots:    c.auditSlots,
		Valid:    envelope.ValidID,
	})
}

// Shutdown ends only this slot. The backend closes its log after settlement.
func (c *Connector) Shutdown() error {
	return c.Capability.Shutdown(func() {})
}

// Close settles the attached sessions and closes their shared log once.
func (c *ConnectorParts) Close(slots ...*Connector) error {
	sessions := connectorsvc.New(connectorsvc.Deps[Connector]{
		Slots:    slots,
		Cancel:   func(slot *Connector) { slot.Cancel() },
		Settle:   (*Connector).Shutdown,
		CloseLog: c.Log.Close,
	})
	return c.backend.Close(func() error {
		_, err := sessions.Shutdown(context.Background(), connectorsvc.ShutdownCommand{})
		return err
	}, c.backend.Cancel)
}

// Stopped records, after every other owner closed, how the core's stop ended:
// closed is what the close of those owners answered.
func (c *ConnectorParts) Stopped(closed error) {
	c.Log.Retired(closed)
}

// Methods are the host-pipe methods of the operations log.
func (c *ConnectorParts) Methods() map[string]envelope.Method {
	return c.Log.HostMethods()
}

// Route builds the slot's execution route and socket methods. The handlers are
// bound to the slot.
func (c *Connector) Route(parts *rootcap.Parts[map[string]envelope.Method], slot *sessioncap.Slot[*rootcap.Parts[map[string]envelope.Method]], ceiling connector.ExecutionCeiling) error {
	native := c.Native()
	route, err := executioncap.NewRoute(c.Journal, parts.Owner, ceiling, native, c.Clock)
	if err != nil {
		return err
	}
	parts.Route = route
	id := c.identify()
	service := workspacesvc.New(workspacesvc.Deps{
		Clock: c.Clock,
		Route: func() (computercapabilityport.ReadRoute, error) { return route, nil },
	})
	calls := workspacerpc.Serve(service)
	served, authorize := calls.Methods(workspacerpc.Peer(id.ProfileID, id.BackendGeneration), c.typed, true), calls.Authorize
	renewal := &publicationcap.Renewal{
		Owner:       parts.Owner,
		Publication: slot.Publication(),
		Host:        slot.Host(),
		Seal:        ceiling,
	}
	route.BeforeAdmission = publicationcap.For(c.root, renewal).BeforeAdmission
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
			selected := shellclient.ForGrant(ceiling.Participant.Grant.Commands, c.shell, c.Backend(), c.Clock)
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
func (c *Connector) Start(lifetime context.Context, parts *rootcap.Parts[map[string]envelope.Method], binding identity.Binding) (clientport.ConnectorTransport, error) {
	return c.Dial(lifetime, connectorclient.BindingToWire(binding), parts.Methods)
}

// ConnectionCalls is the connector's life, where this launch has its owner. An answer
// with the settings carries what state reads. The claim spends a command's
// operation ID. A desktop that is gone abandons what a start waits for.
func ConnectionCalls(linked *connectioncap.Capability, state func(context.Context) (*computerv1.SettingsState, error),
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
func ConnectorCalls[A any](attached *sessioncap.Capability[A]) invocation.Group {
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
func SlotConnectorCalls[A any](attached *sessioncap.Capability[A], slot sessioncap.SlotHandle) (map[string]envelope.Method, error) {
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
func MutationCalls(commands func() *mutationsvc.Service, slot computercapabilityport.Slot, check func(context.Context, identity.Execution) error) invocation.Group {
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
func SlotMutationCalls(commands func() *mutationsvc.Service, slot computercapabilityport.Slot, check func(context.Context, identity.Execution) error) (map[string]envelope.Method, error) {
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
	commands := ownersvc.New(ownersvc.Deps{
		Commands:    c.Commands(),
		Valid:       envelope.ValidID,
		WithTimeout: context.WithTimeout,
	})
	return invocation.Group{
		Register:   func(server *connect.Server) { ownerrpc.New(commands).Register(server) },
		Procedures: []string{computerv1connect.OwnerServiceListProcedure, computerv1connect.OwnerServiceStopProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{ownerrpc.Methods(opened)}
		},
	}
}
