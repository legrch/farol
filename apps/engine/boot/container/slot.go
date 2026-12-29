package container

// The connector of one root and the parts of its slot. A connector is composed
// once, before parts of its root exist and before tests or serve have replaced
// their doubles, so these are read late, each at the moment a call needs it:
// the journal, the clock, the dial, the audit filter, the observer, the native
// files and the log from the connector's fields; the writer of the edits and of
// the commands, the shell, the selected Codex read and the handoff through the
// functions composition gives; and the root's identity and workspace from the
// root. What the session service takes at composition (its clock, its timers,
// the edits it calls home) stays as it was then.

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	processinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// What the services answer the session for the slot of a root.
type (
	connectorPublications struct {
		publication.Session[*ConnectorParts]
	}
	connectorOwners struct {
		connectorsvc.Session[*ConnectorParts]
	}
	connectorChecks struct {
		workspacesvc.Session[*ConnectorParts]
	}
	connectorRoutes struct {
		execution.Session[*ConnectorParts]
	}
)

// Connector implements the ports of the one connector session of a backend
// lifetime over one root. The session service is the only writer of the slot.
type Connector struct {
	connectorPublications
	connectorOwners
	connectorChecks
	connectorRoutes
	// Service is the session of the one slot.
	Service *sessionsvc.Service[*ConnectorParts]
	// Lifetime is the backend lifetime and Cancel ends it.
	Lifetime context.Context
	Cancel   context.CancelFunc
	Native   func() computerstore.Files
	Journal  computerrepo.ConnectorJournal
	Clock    computerport.Clock
	Dial     func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error)
	// AuditFilter is selected by trusted composition only; nil makes audit
	// text unavailable.
	AuditFilter processsvc.AuditScalarFilter
	// Observe selects the physical workspace observer of one original seal.
	Observe func(processsvc.Seal) (processsvc.ObservationWorkspace, error)
	// Log is the root's operations log: on the host pipe, and to the process
	// attached to a slot under that slot's path authority.
	Log auditrpc.Pipes

	// root is the publication state of the root and claims consumes one
	// ingress operation ID in its one claim set.
	root     *publication.Service
	claims   func(string) error
	identify func() computerclient.ConnectorIdentity
	// status is the Access Store's current approval generation.
	status func(context.Context) (uint64, bool, error)
	// edits and commands are the root's mutation owner as it is now, and shell
	// the selected shell producer, nil when none was composed.
	edits      func() mutationsvc.Writer
	commands   func() processsvc.Writer
	shell      func() computercapability.ShellSelection
	codex      func() *selection.HostRead
	handoff    func() *handoffsvc.Run
	typed      workspacerpc.Typed
	auditSlots chan struct{}
	// home answers the ports of the slots. Composition makes it once: ports
	// compare it.
	home *sessionsvc.SlotHome[*ConnectorParts]
}

// ConnectorParts are the parts of one slot the session service never inspects:
// the host guard and concrete owner, the route with its socket methods and built
// renewal scope, and the renewal scope once the slot started. The ports write
// each field once, in that order.
type ConnectorParts struct {
	Guard *publication.Guard
	Owner *connectorsvc.Service
	Route *execution.Route
	// Scratch reads a self-test's fixture in the files Route serves; nil without
	// a workspace.
	Scratch computerstore.ScratchReader
	Methods map[string]envelope.Method
	publication.Renewals
}

// connector is the one connector of this root. The late parts are read from the
// root when called.
func (s *ComputerIngress) connector(ctx context.Context, buildID string, journal computerrepo.ConnectorJournal, clock computerport.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*Connector, error) {
	return ComputerConnector(ctx, s.held, s.root, s.typed,
		func() mutationsvc.Writer { return s.mutations.EditWriter(mutationsvc.RootOf(s.root)) },
		func() processsvc.Writer { return s.mutations.CommandWriter() },
		func() computercapability.ShellSelection { return s.processes },
		func() *selection.HostRead { return s.codexRead }, func() *handoffsvc.Run { return s.handoff }, buildID, journal, clock, start, originalStop, restriction)
}

// ComputerConnector composes the one connector of a root and its one session.
// Its admission is constructed here, once per backend lifetime. edits, commands,
// shell, codex and handoff answer with what the root has when the connector is
// called. A nil originalStop or restriction refuses the Close that needs it.
func ComputerConnector(ctx context.Context, held rootinfra.Root, root *publication.Service, typed workspacerpc.Typed,
	edits func() mutationsvc.Writer, commands func() processsvc.Writer, shell func() computercapability.ShellSelection,
	codex func() *selection.HostRead, handoff func() *handoffsvc.Run,
	buildID string, journal computerrepo.ConnectorJournal, clock computerport.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error),
	originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*Connector, error) {
	err := connectorrpc.Owned(ctx != nil && ctx.Err() == nil, held.Claim != nil, held.Native != nil, root != nil, edits != nil, commands != nil, shell != nil, codex != nil, handoff != nil, journal != nil, clock != nil, start != nil)
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(ctx)
	c := &Connector{Lifetime: lifetime, Cancel: cancel, Native: held.Native, Journal: journal, Clock: clock, Dial: start,
		AuditFilter: processinfra.NewScalarFilter(), Observe: processsvc.ObserveOver(processinfra.NewObservationWorkspace),
		root: root, claims: held.Claim, identify: sessionsvc.IdentityOf(func() string { return buildID }, held.Identity),
		status: func(ctx context.Context) (uint64, bool, error) {
			status, err := held.Store().Status(ctx)
			return status.Generation, status.ApprovalPresent, err
		},
		edits: edits, commands: commands, shell: shell, codex: codex, handoff: handoff, typed: typed, auditSlots: make(chan struct{}, 2),
		connectorPublications: connectorPublications{publication.Session[*ConnectorParts]{Publications: root, Authority: settingsAuthority(held, root),
			Slot: func(p *ConnectorParts) *publication.Renewals { return &p.Renewals }}},
		connectorOwners: connectorOwners{connectorsvc.Session[*ConnectorParts]{Owner: func(p *ConnectorParts) *connectorsvc.Service { return p.Owner }, Unavailable: workspacect.StoreUnavailable}},
		connectorChecks: connectorChecks{workspacesvc.Session[*ConnectorParts]{Route: func(p *ConnectorParts) (computerstore.Workspace, computerport.Clock) {
			return p.Route.Workspace, p.Route.Clock
		}, Refusal: workspacect.Refusal}},
		connectorRoutes: connectorRoutes{execution.Session[*ConnectorParts]{Route: func(p *ConnectorParts) *execution.Route { return p.Route }}}}
	c.home = connectorHome(c)
	c.Service, err = sessionsvc.New(sessionsvc.Dependencies[*ConnectorParts]{Lifetime: c.Lifetime, Cancel: c.Cancel, Admission: admission.New(), Clock: c.Clock,
		Timers: systemclock.System{}, Root: c, OriginalStop: originalStop, Restriction: restriction, Unavailable: workspacect.StoreUnavailable,
		Settings: c, Gate: c, Home: c.Edits(), IDs: connectorrpc.IDs{}, Codec: connectorinfra.Codec{LifecycleRoot: profile.ValidPath},
		Parts: c, Journal: c, Observer: c, Checks: c, Verifier: c, Digests: connectorinfra.Digest{}})
	if err != nil {
		c.Cancel()
		return nil, workspacect.StoreUnavailable()
	}
	return c, nil
}

// connectorHome is one root as its slots' ports ask it.
func connectorHome(c *Connector) *sessionsvc.SlotHome[*ConnectorParts] {
	return &sessionsvc.SlotHome[*ConnectorParts]{
		Composed: func() bool { return c.root != nil },
		Writes: func() bool {
			edits := c.edits()
			return edits.Records != nil && edits.Joined
		},
		Guarded: func(p *ConnectorParts) bool { return p.Guard != nil },
		Joins:   func(p *ConnectorParts) bool { return p.Guard.Joins(c.root) },
		Routed:  func(p *ConnectorParts) bool { return p.Route != nil },
		Issues:  func(p *ConnectorParts) bool { return p.Route.Issuer != nil },
		Sealed:  func(p *ConnectorParts) authority.Approval { return p.Route.Sealed },
		Admit: func(ctx context.Context, p *ConnectorParts, kind authority.Capability) (computercapability.Execution, error) {
			lease, err := p.Route.Admit(ctx, kind)
			if err != nil {
				return nil, err
			}
			return lease, nil
		},
		Current: func(ctx context.Context, p *ConnectorParts, host connectordomain.Host, inspect func(bool) error) error {
			return p.Guard.WithConnectorCurrent(ctx, host, inspect)
		},
	}
}

// Claim consumes one ingress operation ID for this backend lifetime.
func (c *Connector) Claim(operation string) error { return c.claims(operation) }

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
func (c *Connector) SlotPort(slot *sessionsvc.Slot[*ConnectorParts]) sessionsvc.SlotPort[*ConnectorParts] {
	return sessionsvc.PortOf(slot, c.home)
}

// Edits is the owner of the edits over this root. Without a writer it refuses
// every one.
func (c *Connector) Edits() mutationsvc.Session {
	return mutationsvc.Session{Writer: c.edits, Lock: func() mutationsvc.Gate { return &sync.Mutex{} },
		Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable,
		Identify: c.identify, Shell: c.shell, Clock: func() computerport.Clock { return c.Clock }}
}

// Commands is the owner of the commands over this root. Without a writer it has
// none.
func (c *Connector) Commands() processsvc.Root {
	return processsvc.Root{Writer: c.commands, Timers: systemclock.System{},
		Gate: func() processsvc.Gate { return &sync.Mutex{} }, Valid: envelope.ValidID, Retirement: processRetirement, WithTimeout: context.WithTimeout,
		Identity: c.identify, Claim: c.claims, Observe: c.Observe, Clock: func() computerport.Clock { return c.Clock },
		Lifetime: c.Lifetime, Filter: c.AuditFilter, Codec: connectorinfra.AuditCodec{}, Slots: c.auditSlots}
}

// Writes and Runs are the operations of the edits and of the commands over the
// root as it is when they are asked for.
func (c *Connector) Writes() *mutationsvc.Connector { return c.Edits().Connector() }
func (c *Connector) Runs() *processsvc.Connector    { return c.Commands().Connector() }

// processRetirement is the refusal a failed process drain leaves on the ledger.
func processRetirement() error {
	return &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
}

// ApprovalGeneration is the Access Store's current approval generation.
func (c *Connector) ApprovalGeneration(ctx context.Context) (uint64, bool, error) {
	return c.status(ctx)
}

// Shutdown settles the slot within five seconds and ends the lifetime.
func (c *Connector) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Settle(ctx)
}

// Settle is Shutdown under the caller's bound. The log closes first. A connector
// that was not composed has no session to end.
func (c *Connector) Settle(ctx context.Context) error {
	c.Log.Close()
	return desktoplifetime.Owned(c.Service, func(s *sessionsvc.Service[*ConnectorParts]) error {
		_, err := s.Shutdown(ctx, sessionsvc.ShutdownCommand{})
		return err
	})()
}

// Stopped records, after every other owner closed, how the core's stop ended:
// closed is what the close of those owners answered.
func (c *Connector) Stopped(closed error) { c.Log.Stopped(closed == nil) }

// Methods are the host-pipe methods of the operations log.
func (c *Connector) Methods() map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	maps.Copy(methods, c.Log.Host())
	return methods
}

// Guard builds the slot's host guard; the slot's parts hold it from here on.
func (c *Connector) Guard(host connectordomain.Host, bound connectorwire.Publication, fence uint64) (*ConnectorParts, computercapability.ConnectorRevocation) {
	guard := publication.NewGuard(c.root, &sync.Mutex{}, c.Lifetime, host, bound, fence)
	return &ConnectorParts{Guard: guard}, guard
}

// Owner builds the slot's participant owner over its guard.
func (c *Connector) Owner(parts *ConnectorParts, launch computerrepo.ConnectorLaunch) (computercapability.ConnectorParticipant, error) {
	owner, err := connectorsvc.New(&sync.Mutex{}, c.Journal, parts.Guard, c.Clock, launch)
	if err != nil {
		return nil, err
	}
	parts.Owner = owner
	return connectorsvc.Borrow(owner), nil
}

// Route builds the slot's execution route and socket methods. The handlers are
// bound to the slot.
func (c *Connector) Route(parts *ConnectorParts, slot *sessionsvc.Slot[*ConnectorParts], ceiling connectordomain.ExecutionCeiling) (*connectordomain.CodexRead, error) {
	native := c.Native()
	route, err := execution.NewRoute(c.Journal, connectorsvc.Borrow(parts.Owner), execution.Ceiling{Participant: ceiling.Participant, Approval: ceiling.Approval}, native, c.Clock)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	parts.Route, parts.Scratch = route, native
	id := c.identify()
	served, authorize := workspacerpc.Slot(c.typed)(workspacerpc.RouteOf(route), wire.Context{ProfileId: id.ProfileID, BackendGeneration: id.BackendGeneration})
	renewal := &publication.Renewal{Owner: connectorsvc.Borrow(parts.Owner), Publication: slot.Publication(), Host: slot.Host(), Seal: ceiling}
	route.BeforeAdmission = func(ctx context.Context) error {
		_, err := publication.For(c.root, renewal).Refresh(ctx, publication.RefreshCommand{})
		return err
	}
	var read *connectordomain.CodexRead
	methods, err := connectorrpc.SocketMethods{
		Workspace:    func() (map[string]envelope.Method, error) { return served, nil },
		Verification: func() (map[string]envelope.Method, error) { return bind.SlotConnector(c.Service, slot) },
		Reads: func() (added map[string]envelope.Method, err error) {
			added, read, err = codexMethods(c.Lifetime, c.root, c.codex(), c.handoff(), slot)
			return added, err
		},
		Editing: func() bool { return c.edits().Records != nil },
		Edits: func() (map[string]envelope.Method, error) {
			return bind.SlotMutation(c.Writes, c.SlotPort(slot), c.Confirm(slot))
		},
		Selected: func() connectorrpc.MethodGroup {
			selected := c.shell()
			return connectorrpc.GroupWhen(selected != nil, func() (map[string]envelope.Method, error) {
				return bind.SlotProcess(c.Runs, c.SlotPort(slot), c.Confirm(slot), processsvc.SelectShell(selected, processct.ServiceFailure))
			})
		},
		Log: func() (map[string]envelope.Method, error) { return c.Log.Socket(authorize), nil },
	}.Merge()
	if err != nil {
		return nil, err
	}
	parts.Methods, parts.Built = methods, renewal
	return read, nil
}

// Confirm confirms that a request's execution still names slot.
func (c *Connector) Confirm(slot *sessionsvc.Slot[*ConnectorParts]) func(context.Context, connectorwire.Execution) error {
	return sessionsvc.Confirmation[*ConnectorParts]{Sessions: c.Service, Slot: slot}.Confirm
}

// Start starts the slot's endpoint with its socket methods.
func (c *Connector) Start(lifetime context.Context, parts *ConnectorParts, binding connectorwire.Binding) (computerclient.ConnectorTransport, error) {
	return c.Dial(lifetime, connectorinfra.BindingToWire(binding), parts.Methods)
}
