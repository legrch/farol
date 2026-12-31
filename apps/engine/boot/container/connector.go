package container

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	admissioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/admission"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	processcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	outputdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	mutationrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/mutation"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	processinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
)

// What the services answer the session for the slot of a root.
type (
	connectorPublications struct {
		publication.Session[*ConnectorParts]
	}
	connectorOwners struct {
		connectorcap.Session[*ConnectorParts]
	}
)

// lateConfirmations is the settings owner as the connector tells it of a call of
// ChatGPT: that one is composed after the connector. Until it is there, a nil one
// records nothing.
type lateConfirmations struct{ *settingscap.Capability }

// Connector implements the ports of the one connector session of a backend
// lifetime over one root. The session capability is the only writer of the slot.
type Connector struct {
	connectorPublications
	connectorOwners
	// Service is the session of the one slot.
	Service *sessioncap.Capability[*ConnectorParts]
	// confirmations records that ChatGPT called over a slot's socket.
	confirmations lateConfirmations
	// Lifetime is the backend lifetime and Cancel ends it.
	Lifetime context.Context
	Cancel   context.CancelFunc
	Native   func() computerstore.Files
	Journal  computerrepo.ConnectorJournal
	Clock    computerport.Clock
	Dial     func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error)
	// AuditFilter is selected by trusted composition only; nil makes audit
	// text unavailable.
	AuditFilter outputdomain.Filter
	// Observe selects the physical workspace observer of one original seal.
	Observe func(processdomain.Seal) (computerclient.ObservationWorkspace, error)
	// Log is the root's operations log: on the host pipe, and to the process
	// attached to a slot under that slot's path authority.
	Log auditrpc.Pipes

	// root is the publication state of the root and claims consumes one
	// ingress operation ID in its one claim set.
	root     *publication.Capability
	claims   func(string) error
	identify func() computerclient.ConnectorIdentity
	// status is the Access Store's current approval generation.
	status func(context.Context) (uint64, bool, error)
	// edits and commands are the root's mutation owner as it is now, and shell
	// the selected shell producer, nil when none was composed.
	edits        func() writecap.Writer
	commands     func() commandcap.Writer
	shell        func() computercapability.ShellSelection
	shellRefusal processdomain.NativeRefusalReason
	handoff      func(capability.HandoffSlot) *handoffsvc.Service
	typed        workspacerpc.Typed
	auditSlots   chan struct{}
	// home answers the ports of the slots. Composition makes it once: ports
	// compare it.
	home *sessioncap.SlotHome[*ConnectorParts]
}

// ConnectorParts are the parts of one slot the session never inspects:
// the host guard and concrete owner, the route with its socket methods and built
// renewal scope, and the renewal scope once the slot started. The ports write
// each field once, in that order.
type ConnectorParts struct {
	Guard   *publication.Guard
	Owner   *connectorcap.Capability
	Route   *execution.Capability
	Methods map[string]envelope.Method
	publication.Renewals
}

// LendRead lends one read of the slot's route.
func (p *ConnectorParts) LendRead(ctx context.Context) (time.Time, func(context.Context) error, error) {
	return p.Route.Lend(ctx, authority.Read)
}

// connector is the one connector of this root. The late parts are read from the
// root when called.
func (s *ComputerIngress) connector(ctx context.Context, buildID string, journal computerrepo.ConnectorJournal, clock computerport.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*Connector, error) {
	return ComputerConnector(ctx, s.held, s.root, s.typed,
		func() writecap.Writer { return s.mutations.EditWriter(mutationcap.RootOf(s.root)) },
		func() commandcap.Writer { return s.mutations.CommandWriter() },
		func() computercapability.ShellSelection { return s.processes },
		func(slot capability.HandoffSlot) *handoffsvc.Service {
			served := s.handoff
			served.Slot = slot
			return handoffsvc.New(served)
		}, buildID, journal, clock, systemclock.System{}, start, originalStop, restriction)
}

// ComputerConnector composes the one connector of a root and its one session.
// Its admission is constructed here, once per backend lifetime. edits, commands,
// shell and handoff answer with what the root has when the connector is
// called. A nil originalStop or restriction refuses the Close that needs it.
func ComputerConnector(ctx context.Context, held rootinfra.Root, root *publication.Capability, typed workspacerpc.Typed,

	edits func() writecap.Writer, commands func() commandcap.Writer, shell func() computercapability.ShellSelection,
	handoff func(capability.HandoffSlot) *handoffsvc.Service,
	buildID string, journal computerrepo.ConnectorJournal, clock computerport.Clock, timers computerclient.Timers, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error),
	originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*Connector, error) {
	err := connectorrpc.Owned(ctx != nil && ctx.Err() == nil, held.Claim != nil, held.Native != nil, root != nil, edits != nil, commands != nil, shell != nil, handoff != nil, journal != nil, clock != nil, timers != nil, start != nil)
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(ctx)
	c := &Connector{Lifetime: lifetime, Cancel: cancel, Native: held.Native, Journal: journal, Clock: clock, Dial: start,
		AuditFilter: processinfra.NewScalarFilter(), Observe: processsvc.ObserveOver(processinfra.NewObservationWorkspace),
		root: root, claims: held.Claim, identify: sessioncap.IdentityOf(func() string { return buildID }, held.Identity),
		status: held.SessionStatus,
		edits:  edits, commands: commands, shell: shell, shellRefusal: processdomain.RefusalAdmissionPolicy, handoff: handoff, typed: typed, auditSlots: make(chan struct{}, 2),
		connectorPublications: connectorPublications{publication.Session[*ConnectorParts]{Publications: root, Authority: root.Approval,
			Slot: func(p *ConnectorParts) *publication.Renewals { return &p.Renewals }}},
		connectorOwners: connectorOwners{connectorcap.Session[*ConnectorParts]{Owner: func(p *ConnectorParts) *connectorcap.Capability { return p.Owner }, Unavailable: workspacedomain.Unavailable}}}
	c.home = connectorHome(c)
	c.Service, err = sessioncap.New(sessioncap.Dependencies[*ConnectorParts]{Lifetime: c.Lifetime, Cancel: c.Cancel, Admission: admissioncap.New(), Clock: c.Clock,
		Timers: timers, Root: c, OriginalStop: originalStop, Restriction: restriction, Unavailable: workspacedomain.Unavailable,
		Settings: c, Gate: c, Home: c.Edits(), IDs: connectorrpc.IDs{}, Codec: connectorinfra.Codec{LifecycleRoot: profile.ValidPath},
		Parts: c, Journal: c, Observer: c, Verifier: c, Confirmations: &c.confirmations})
	if err != nil {
		c.Cancel()
		return nil, connectorrpc.CompositionFailure(err)
	}
	return c, nil
}

// connectorHome is one root as its slots' ports ask it.
func connectorHome(c *Connector) *sessioncap.SlotHome[*ConnectorParts] {
	return &sessioncap.SlotHome[*ConnectorParts]{
		Composed: func() bool { return c.root != nil },
		Writes:   func() bool { return c.edits().Serves() },
		Guarded:  func(p *ConnectorParts) bool { return p.Guard != nil },
		Joins:    func(p *ConnectorParts) bool { return p.Guard.Joins(c.root) },
		Routed:   func(p *ConnectorParts) bool { return p.Route != nil },
		Issues:   func(p *ConnectorParts) bool { return p.Route.Clock != nil },
		Sealed:   func(p *ConnectorParts) authority.Approval { return p.Route.Sealed },
		Admit: func(ctx context.Context, p *ConnectorParts, kind authority.Capability) (computercapability.Execution, error) {
			return p.Route.Admit(ctx, kind)
		},
		Current: func(ctx context.Context, p *ConnectorParts, host connectordomain.Host, inspect func(bool) error) error {
			return p.Guard.WithConnectorCurrent(ctx, host, inspect)
		},
	}
}

// AdmitVerification admits the catalogue lease of an observation on the slot's
// route.
func (c *Connector) AdmitVerification(ctx context.Context, p *ConnectorParts) (computercapability.VerificationLease, error) {
	return p.Route.AdmitCatalogue(ctx)
}

// Claim consumes one ingress operation ID for this backend lifetime.
func (c *Connector) Claim(operation string) error {
	return c.claims(operation)
}

// WithdrawConnector revokes one durable participant.
func (c *Connector) WithdrawConnector(ctx context.Context, participantID string) error {
	return c.Journal.WithdrawConnector(ctx, participantID)
}

// WithSnapshot reads one participant from the journal.
func (c *Connector) WithSnapshot(ctx context.Context, participantID string, inspect func(computerport.AccessSnapshot) error) error {
	return c.Journal.WithSnapshot(ctx, participantID, inspect)
}

// SlotPort is slot as the connector operations use it. A connector that was not
// composed gives a slot without a root, which is never ready.
func (c *Connector) SlotPort(slot *sessioncap.Slot[*ConnectorParts]) sessioncap.SlotPort[*ConnectorParts] {
	return sessioncap.PortOf(slot, c.home)
}

// Edits are the attempts of the edits over this root, and the home of its
// session. Without a writer it has none.
func (c *Connector) Edits() *writecap.Capability {
	return writecap.New(writecap.Dependencies{Writer: c.edits, Identity: c.identify,
		Shell: func() (computercapability.ShellSelection, processdomain.NativeRefusalReason) {
			return c.shell(), c.shellRefusal
		}})
}

// Commands are the attempts of the commands over this root. Without a writer it
// has none.
func (c *Connector) Commands() *commandcap.Capability {
	return commandcap.New(commandcap.Dependencies{Writer: c.commands, Identity: c.identify,
		Clock: func() computerport.Clock { return c.Clock }, Timers: systemclock.System{}, Lifetime: c.Lifetime,
		Filter: c.AuditFilter, Codec: connectorinfra.AuditCodec{}, Slots: c.auditSlots, Valid: envelope.ValidID,
		Retirement: mutationrpc.ProcessRetirement})
}

// Writes and Runs are the operations of the edits and of the commands over the
// root as it is when they are asked for.
func (c *Connector) Writes() *mutationsvc.Service {
	return mutationsvc.New(mutationsvc.Dependencies{Writes: c.Edits(), Identity: c.identify,
		Engine:   func() computercapability.MutationEngine { return c.edits().Engine },
		Digester: func() computerclient.MutationDigester { return c.edits().Digester },
		Clock:    func() computerport.Clock { return c.Clock }, Valid: envelope.ValidID, Unavailable: workspacedomain.Unavailable})
}

func (c *Connector) Runs() *processsvc.Service {
	return processsvc.New(processsvc.Dependencies{Commands: c.Commands(),
		Engine: processcap.New(processcap.Dependencies{Gate: func() gate.Gate { return &sync.Mutex{} },
			Clock: func() computerport.Clock { return c.Clock }}),
		Identity: c.identify, Claim: c.claims, Observe: c.Observe, Filter: c.AuditFilter,
		Timers: systemclock.System{}, Slots: c.auditSlots, Valid: envelope.ValidID})
}

// Shutdown settles the slot within five seconds and ends the lifetime.
func (c *Connector) Shutdown() error {
	return connectorrpc.Shutdown(c.Settle)
}

// Settle is Shutdown under the caller's bound. The log closes first. A connector
// that was not composed has no session to end.
func (c *Connector) Settle(ctx context.Context) error {
	return connectorrpc.Settle(ctx, c.Log.Close, func() *sessioncap.Capability[*ConnectorParts] { return c.Service })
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

// Guard builds the slot's host guard; the slot's parts hold it from here on.
func (c *Connector) Guard(host connectordomain.Host, bound connectorwire.Publication, fence uint64) (*ConnectorParts, computercapability.ConnectorRevocation) {
	guard := publication.NewGuard(c.root, &sync.Mutex{}, c.Lifetime, host, bound, fence)
	return &ConnectorParts{Guard: guard}, guard
}

// Owner builds the slot's participant owner over its guard.
func (c *Connector) Owner(parts *ConnectorParts, launch computerrepo.ConnectorLaunch) (computercapability.ConnectorParticipant, error) {
	owner, err := connectorcap.New(&sync.Mutex{}, c.Journal, parts.Guard, c.Clock, launch)
	if err != nil {
		return nil, err
	}
	parts.Owner = owner
	return owner, nil
}

// Route builds the slot's execution route and socket methods. The handlers are
// bound to the slot.
func (c *Connector) Route(parts *ConnectorParts, slot *sessioncap.Slot[*ConnectorParts], ceiling connectordomain.ExecutionCeiling) error {
	native := c.Native()
	route, err := execution.NewRoute(c.Journal, parts.Owner, ceiling, native, c.Clock)
	if err != nil {
		return connectorrpc.CompositionFailure(err)
	}
	parts.Route = route
	id := c.identify()
	served, authorize := workspacerpc.Slot(c.typed)(workspacerpc.RouteOf(route), rootinfra.Peer(id.ProfileID, id.BackendGeneration))
	renewal := &publication.Renewal{Owner: parts.Owner, Publication: slot.Publication(), Host: slot.Host(), Seal: ceiling}
	route.BeforeAdmission = publication.For(c.root, renewal).BeforeAdmission
	methods, err := connectorrpc.SocketMethods{
		Workspace:    func() (map[string]envelope.Method, error) { return served, nil },
		Verification: func() (map[string]envelope.Method, error) { return bind.SlotConnector(c.Service, slot) },
		Reads:        func() (map[string]envelope.Method, error) { return invocation.Open(handoffGroup(c.handoff, parts)) },
		Editing:      func() bool { return c.edits().Editing() },
		Edits: func() (map[string]envelope.Method, error) {
			return bind.SlotMutation(c.Writes, c.SlotPort(slot), c.Confirm(slot))
		},
		Selected: func() connectorrpc.MethodGroup {
			selected := shellinfra.ForGrant(ceiling.Participant.Grant.Commands, c.shell, c.Lifetime, c.Clock)
			return connectorrpc.ShellGroup(selected, func() (map[string]envelope.Method, error) {
				return bind.SlotProcess(c.Runs, c.SlotPort(slot), c.Confirm(slot), selected)
			})
		},
		Log: func() (map[string]envelope.Method, error) { return c.Log.Socket(authorize), nil },
	}.Merge()
	if err != nil {
		return err
	}
	parts.Methods, parts.Built = methods, renewal
	return nil
}

// Confirm confirms that a request's execution still names slot.
func (c *Connector) Confirm(slot *sessioncap.Slot[*ConnectorParts]) func(context.Context, connectorwire.Execution) error {
	return sessioncap.Confirmation[*ConnectorParts]{Sessions: c.Service, Slot: slot}.Confirm
}

// Start starts the slot's endpoint with its socket methods.
func (c *Connector) Start(lifetime context.Context, parts *ConnectorParts, binding connectorwire.Binding) (computerclient.ConnectorTransport, error) {
	return c.Dial(lifetime, connectorinfra.BindingToWire(binding), parts.Methods)
}
