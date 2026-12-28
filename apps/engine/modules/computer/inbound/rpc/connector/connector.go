package connector

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

// Writer is the root's mutation owner as it is now, as its edits and its
// commands use it. The zero value is a composition without one.
type Writer struct {
	Edits    mutationsvc.Writer
	Commands processsvc.Writer
}

// OperationLog is the root's operations log as this connector offers it: on the
// host pipe, and to the process attached to a slot under that slot's path
// authority. The connector only carries the methods.
type OperationLog interface {
	Host() map[string]envelope.Method
	Socket(authorize func(context.Context, workspacect.ReadRequest) string) map[string]envelope.Method
	Close()
	Stopped(confirmed bool)
}

// Dependencies are the parts of one root a connector is composed over. A
// function is read when it is called, never at construction, so the identity,
// the workspace, the mutation owner and the shell producer are the ones the
// root holds then. Journal, Clock and Dial are read from here at each use.
type Dependencies struct {
	// Lifetime is the backend lifetime and Cancel ends it. Compose derives both
	// from its context.
	Lifetime context.Context
	Cancel   context.CancelFunc

	// Publications is the root's publication state and Claims consumes one
	// ingress operation ID in its one claim set.
	Publications *publication.Service
	Claims       func(string) error
	Identify     func() client.ConnectorIdentity
	Native       func() store.Workspace
	// Status is the Access Store's current approval generation.
	Status func(context.Context) (uint64, bool, error)
	// Authority takes the Settings authority of one publication.
	Authority func(context.Context, domain.Publication) (capability.CurrentOwnerApproval, error)
	// Writer is the root's mutation owner and Shell the selected shell
	// producer, nil when none was composed.
	Writer func() Writer
	Shell  func() capability.ShellSelection
	// Reads adds the socket methods of one slot another module owns, with the
	// selection the Open reports. It runs under the connector owner's current
	// publication and nil adds nothing.
	Reads func(*Slot) (map[string]envelope.Method, *domain.CodexRead, error)
	// Workspace serves the workspace of one route to a peer: the methods of a
	// slot's socket, and the check of one read that the operations log asks for.
	Workspace func(*execution.Route, wire.Context) (map[string]envelope.Method, func(context.Context, workspacect.ReadRequest) string)
	// Verifies serves the verification of one slot on the slot's own socket, over
	// the session that owns the slot.
	Verifies func(*session.Service[*Parts], session.SlotHandle) (map[string]envelope.Method, error)
	// Mutations serves the writes of one slot over the typed contract, over the
	// operations, the slot and its check; nil offers none.
	Mutations func(func() *mutationsvc.Connector, capability.Slot, func(context.Context, domain.Execution) error) (map[string]envelope.Method, error)
	// Processes serves the commands of one slot the same way, over the selected
	// shell; nil offers none.
	Processes func(func() *processsvc.Connector, capability.Slot, func(context.Context, domain.Execution) error, capability.ShellSelection) (map[string]envelope.Method, error)
	// Log is the root's operations log, nil where this connector offers none.
	Log OperationLog

	Journal repo.ConnectorJournal
	Clock   port.Clock
	Dial    func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (client.ConnectorTransport, error)
	// Bound is the wire's form of the binding an endpoint is started for.
	Bound func(domain.Binding) wire.ComputerConnectorBinding
	// IDs and Codec are the host edge of an Open.
	IDs          client.IDs
	Codec        client.ConnectorCodec
	Admission    client.Admission
	OriginalStop repo.OriginalStopValidator
	Restriction  repo.StopRestriction
	// AuditFilter is selected by trusted composition only; nil makes audit
	// text unavailable.
	AuditFilter processsvc.AuditScalarFilter
	// AuditCodec measures the audit details a process may keep.
	AuditCodec client.AuditCodec
	// Observe selects the physical workspace observer of one original seal.
	Observe func(processsvc.Seal) (processsvc.ObservationWorkspace, error)
	// Digests makes the digests of the session's evidence.
	Digests capability.ConnectorDigester
}

// Connector implements the ports of the one connector session of a backend
// lifetime over one root. The session service is the only writer of the slot.
type Connector struct {
	Dependencies
	publications
	owners
	checks
	routes
	// Service is the session of the one slot.
	Service    *session.Service[*Parts]
	auditSlots chan struct{}
}

// What the services answer the session for the slot of this root.
type (
	publications = publication.Session[*Parts]
	owners       = connectorsvc.Session[*Parts]
	checks       = workspacesvc.Session[*Parts]
	routes       = execution.Session[*Parts]
)

// Compose joins the connector and its one session. A nil OriginalStop or
// Restriction refuses the Close that needs it.
func Compose(ctx context.Context, d Dependencies) (*Connector, error) {
	if ctx == nil || ctx.Err() != nil || d.Publications == nil || d.Claims == nil || d.Identify == nil || d.Native == nil ||
		d.Status == nil || d.Authority == nil || d.Writer == nil || d.Shell == nil || d.Journal == nil || d.Clock == nil || d.Dial == nil || d.Observe == nil || d.Bound == nil || d.IDs == nil || d.Codec == nil || d.AuditCodec == nil || d.Verifies == nil || d.Workspace == nil {
		return nil, workspacect.StoreUnavailable()
	}
	d.Lifetime, d.Cancel = context.WithCancel(ctx)
	c := &Connector{Dependencies: d, auditSlots: make(chan struct{}, 2),
		publications: publications{Publications: d.Publications, Authority: d.Authority, Slot: func(p *Parts) *publication.Renewals { return &p.Renewals }},
		owners:       owners{Owner: func(p *Parts) *connectorsvc.Service { return p.Owner }, Unavailable: workspacect.StoreUnavailable},
		checks:       checks{Route: func(p *Parts) (store.Workspace, port.Clock) { return p.Route.Workspace, p.Route.Clock }, Refusal: workspacect.Refusal},
		routes:       routes{Route: func(p *Parts) *execution.Route { return p.Route }}}
	var err error
	c.Service, err = session.New(session.Dependencies[*Parts]{Lifetime: d.Lifetime, Cancel: d.Cancel, Admission: d.Admission, Clock: d.Clock,
		Timers: systemclock.System{}, Root: c, OriginalStop: d.OriginalStop, Restriction: d.Restriction, Unavailable: workspacect.StoreUnavailable,
		Settings: c, Gate: c, Home: c.Edits(), IDs: d.IDs, Codec: d.Codec, Parts: c, Journal: c, Observer: c, Checks: c, Verifier: c, Digests: d.Digests})
	if err != nil {
		d.Cancel()
		return nil, workspacect.StoreUnavailable()
	}
	return c, nil
}

// Claim consumes one ingress operation ID for this backend lifetime.
func (c *Connector) Claim(operation string) error { return c.Claims(operation) }

// Resumable reports whether the journal can resume a released participant.
func (c *Connector) Resumable() bool {
	_, resumable := c.Journal.(repo.ConnectorResumer)
	return resumable
}

// WithdrawConnector revokes one durable participant.
func (c *Connector) WithdrawConnector(ctx context.Context, participantID string) error {
	return c.Journal.WithdrawConnector(ctx, participantID)
}

// WithSnapshot reads one participant from the journal.
func (c *Connector) WithSnapshot(ctx context.Context, participantID string, inspect func(port.AccessSnapshot) error) error {
	return c.Journal.WithSnapshot(ctx, participantID, inspect)
}

// writer is the root's mutation owner as it is now, none without a connector.
func (c *Connector) writer() Writer {
	if c == nil || c.Writer == nil {
		return Writer{}
	}
	return c.Writer()
}

// Edits is the owner of the edits over this root. Without a connector it
// refuses every one.
func (c *Connector) Edits() mutationsvc.Session {
	edits := mutationsvc.Session{Writer: func() mutationsvc.Writer { return c.writer().Edits }, Lock: func() mutationsvc.Gate { return &sync.Mutex{} },
		Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable}
	if c != nil {
		edits.Identify, edits.Shell, edits.Clock = c.Identify, c.Dependencies.Shell, func() port.Clock { return c.Clock }
	}
	return edits
}

// Commands is the owner of the commands over this root. Without a connector it
// has none.
func (c *Connector) Commands() processsvc.Root {
	commands := processsvc.Root{Writer: func() processsvc.Writer { return c.writer().Commands }, Timers: systemclock.System{},
		Gate: func() processsvc.Gate { return &sync.Mutex{} }, Valid: envelope.ValidID, Retirement: processRetirement, WithTimeout: context.WithTimeout}
	if c != nil {
		commands.Identity, commands.Claim, commands.Observe, commands.Clock = c.Identify, c.Claims, c.Observe, func() port.Clock { return c.Clock }
		commands.Lifetime, commands.Filter, commands.Codec, commands.Slots = c.Lifetime, c.AuditFilter, c.AuditCodec, c.auditSlots
	}
	return commands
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
	return c.Status(ctx)
}

// Shutdown settles the slot within five seconds and ends the lifetime.
func (c *Connector) Shutdown() error {
	if c == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Settle(ctx)
}

// Settle is Shutdown under the caller's bound.
func (c *Connector) Settle(ctx context.Context) error {
	if c.Log != nil {
		c.Log.Close()
	}
	_, err := c.Service.Shutdown(ctx, session.ShutdownCommand{})
	return err
}

// Stopped records, after every other owner closed, how the core's stop ended:
// closed is what the close of those owners answered.
func (c *Connector) Stopped(closed error) {
	if c != nil && c.Log != nil {
		c.Log.Stopped(closed == nil)
	}
}

// Sessions is the owner of the one slot, nil where the launch has no connector.
func (c *Connector) Sessions() *session.Service[*Parts] {
	if c == nil {
		return nil
	}
	return c.Service
}

// Methods are the host-pipe methods of the operations log.
func (c *Connector) Methods() map[string]envelope.Method {
	methods := map[string]envelope.Method{}
	if c.Log != nil {
		maps.Copy(methods, c.Log.Host())
	}
	return methods
}
