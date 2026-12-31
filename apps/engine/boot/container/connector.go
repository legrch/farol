package container

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	admissioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/admission"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	processcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	rootcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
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
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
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
		publication.Session[*rootcap.Parts[map[string]envelope.Method]]
	}
	connectorOwners struct {
		connectorcap.Session[*rootcap.Parts[map[string]envelope.Method]]
	}
)

// lateConfirmations is the settings owner as the connector tells it of a call of
// ChatGPT: that one is composed after the connector. Until it is there, a nil one
// records nothing.
type lateConfirmations struct{ *settingscap.Capability }

// Connector implements the ports of the one connector session of a backend
// lifetime over one root. The session capability is the only writer of the slot.
type Connector struct {
	*rootcap.Capability[map[string]envelope.Method]
	connectorPublications
	connectorOwners
	// Service is the session of the one slot.
	Service *sessioncap.Capability[*rootcap.Parts[map[string]envelope.Method]]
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
}

// connector is the one connector of this root. The late parts are read from the
// root when called.
func (s *ComputerIngress) connector(ctx context.Context, buildID string, journal computerrepo.ConnectorJournal, clock computerport.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*Connector, error) {
	return ComputerConnector(ctx, s.held, s.root, s.typed,
		func() writecap.Writer { return s.mutations.EditWriter(mutationcap.RootOf(s.root)) },
		func() commandcap.Writer { return s.mutations.CommandWriter() },
		func() computercapability.ShellSelection { return s.processes },
		func(slot capability.HandoffSlot) *handoffsvc.Service {
			return handoffsvc.New(s.handoff.For(slot))
		}, buildID, journal, clock, systemclock.System{}, start, originalStop, restriction)
}

// ComputerConnector composes the one connector of a root and its one session.
// Its admission is constructed here, once per backend lifetime. edits, commands,
// shell and handoff answer with what the root has when the connector is
// called. A nil originalStop or restriction refuses the Close that needs it.
func ComputerConnector(ctx context.Context, held accessrepo.Root, root *publication.Capability, typed workspacerpc.Typed,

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
		connectorPublications: connectorPublications{publication.Session[*rootcap.Parts[map[string]envelope.Method]]{Publications: root, Authority: root.Approval,
			Slot: func(p *rootcap.Parts[map[string]envelope.Method]) *publication.Renewals { return &p.Renewals }}},
		connectorOwners: connectorOwners{connectorcap.Session[*rootcap.Parts[map[string]envelope.Method]]{Owner: func(p *rootcap.Parts[map[string]envelope.Method]) *connectorcap.Capability { return p.Owner }, Unavailable: workspacedomain.Unavailable}}}
	c.Capability = rootcap.New(rootcap.Dependencies[map[string]envelope.Method]{Publications: root, Lifetime: lifetime,
		Journal: func() computerrepo.ConnectorJournal { return c.Journal }, Clock: func() computerport.Clock { return c.Clock },
		Claim: func(operation string) error { return c.claims(operation) }, Edits: edits,
		Gate:        func() publication.Gate { return &sync.Mutex{} },
		Sessions:    func() *sessioncap.Capability[*rootcap.Parts[map[string]envelope.Method]] { return c.Service },
		WithTimeout: context.WithTimeout})
	c.Service, err = sessioncap.New(sessioncap.Dependencies[*rootcap.Parts[map[string]envelope.Method]]{Lifetime: c.Lifetime, Cancel: c.Cancel, Admission: admissioncap.New(), Clock: c.Clock,
		Timers: timers, Root: c, OriginalStop: originalStop, Restriction: restriction, Unavailable: workspacedomain.Unavailable,
		Settings: c, Gate: c, Home: c.Edits(), IDs: connectorrpc.IDs{}, Codec: connectorinfra.Codec{LifecycleRoot: profile.ValidPath},
		Parts: c, Journal: c, Observer: c, Verifier: c, Confirmations: &c.confirmations})
	if err != nil {
		c.Cancel()
		return nil, connectorrpc.CompositionFailure(err)
	}
	return c, nil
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

// Shutdown settles the slot within its bound and ends the lifetime.
func (c *Connector) Shutdown() error {
	return c.Capability.Shutdown(c.Log.Close)
}

// Settle is Shutdown under the caller's bound.
func (c *Connector) Settle(ctx context.Context) error {
	return c.Capability.Settle(ctx, c.Log.Close)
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
func (c *Connector) Route(parts *rootcap.Parts[map[string]envelope.Method], slot *sessioncap.Slot[*rootcap.Parts[map[string]envelope.Method]], ceiling connectordomain.ExecutionCeiling) error {
	native := c.Native()
	route, err := execution.NewRoute(c.Journal, parts.Owner, ceiling, native, c.Clock)
	if err != nil {
		return connectorrpc.CompositionFailure(err)
	}
	parts.Route = route
	id := c.identify()
	served, authorize := workspacerpc.Slot(c.typed)(workspacerpc.RouteOf(route), workspacerpc.Peer(id.ProfileID, id.BackendGeneration))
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

// Start starts the slot's endpoint with its socket methods.
func (c *Connector) Start(lifetime context.Context, parts *rootcap.Parts[map[string]envelope.Method], binding connectorwire.Binding) (computerclient.ConnectorTransport, error) {
	return c.Dial(lifetime, connectorinfra.BindingToWire(binding), parts.Methods)
}
