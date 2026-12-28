package connector

import (
	"context"
	"maps"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

// Dependencies are the parts of one root a connector is composed over. A
// function is read when it is called, never at construction, so the identity,
// the workspace, the mutation owner and the shell producer are the ones the
// root holds then. Journal, Clock and Dial are read from here at each use.
type Dependencies struct {
	// Lifetime is the backend lifetime and Cancel ends it. New derives both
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
	// Typed are the calls of a slot's socket that the typed contract serves.
	Typed Typed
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
	// Service is the session of the one slot.
	Service    *session.Service[*Parts]
	auditSlots chan struct{}
}

// New composes the connector and its one session. A nil OriginalStop or
// Restriction refuses the Close that needs it.
func New(ctx context.Context, d Dependencies) (*Connector, error) {
	if ctx == nil || ctx.Err() != nil || d.Publications == nil || d.Claims == nil || d.Identify == nil || d.Native == nil ||
		d.Status == nil || d.Authority == nil || d.Writer == nil || d.Shell == nil || d.Journal == nil || d.Clock == nil || d.Dial == nil || d.Observe == nil || d.Bound == nil || d.IDs == nil || d.Codec == nil || d.Verifies == nil {
		return nil, workspacect.StoreUnavailable()
	}
	d.Lifetime, d.Cancel = context.WithCancel(ctx)
	c := &Connector{Dependencies: d, auditSlots: make(chan struct{}, 2)}
	var err error
	c.Service, err = session.New(session.Dependencies[*Parts]{Lifetime: d.Lifetime, Cancel: d.Cancel, Admission: d.Admission, Clock: d.Clock,
		Timers: systemclock.System{}, Root: c, OriginalStop: d.OriginalStop, Restriction: d.Restriction, Unavailable: workspacect.StoreUnavailable,
		Settings: c, Gate: Gate{Publications: d.Publications}, Home: c, IDs: d.IDs, Codec: d.Codec, Parts: c, Journal: c, Observer: c, Checks: c, Verifier: c, Digests: d.Digests})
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

// SettingsCurrent refuses a publication without current Settings authority.
func (c *Connector) SettingsCurrent(ctx context.Context, publication domain.Publication) error {
	_, err := c.Authority(ctx, publication)
	return err
}

// WithApproval inspects the approval behind the current Settings publication
// under its hold.
func (c *Connector) WithApproval(ctx context.Context, publication domain.Publication, inspect func(*authority.Approval) error) error {
	current, err := c.Authority(ctx, publication)
	if err != nil {
		return err
	}
	return current.WithCurrent(ctx, inspect)
}

// Identity is the root identity as it is now.
func (c *Connector) Identity() client.ConnectorIdentity { return c.Identify() }

// Ledger is the composed mutation ledger of this root.
func (c *Connector) Ledger() repo.ConnectorLedger {
	w := c.writer()
	if w.Records == nil || !w.Joined {
		return nil
	}
	return w.Records
}

// Composition: the shared mutation owner preserves approved write access.
// Shell requires an independently selected producer for the supported native
// build. A ledger of another root refuses every Open.
func (c *Connector) Composition() client.ConnectorComposition {
	w := c.writer()
	return client.ConnectorComposition{Write: w.Records != nil, Shell: c.Shell() != nil && w.Records != nil,
		Foreign: w.Records != nil && !w.Joined}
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
