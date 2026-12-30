package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Selection is a trusted, already qualified producer for one Start. It
// consumes the SAME admitted lease, may inspect native inputs and must not
// reserve, spawn or signal. It returns a fixed physical workspace observer,
// never a body-selected lookup.
type Selection func(context.Context, Execution) (client.Prepared, client.ObservationWorkspace, error)

// ConnectorDependencies are the ports of the connector process operations.
// Without the Ledger, the Journal, Claim, Clock, Timers, Gate or Valid every
// operation refuses. A drain needs the Ledger alone.
type ConnectorDependencies struct {
	// Ledger is the root's operation ledger for process attempts.
	Ledger repo.Ledger[*Attempt]
	// Claim claims an operation ID in the root's one claim set. It is never
	// called with the ledger Gate held.
	Claim func(string) error
	// OwnerID, ComputerID and ProfileID are the root's identity.
	OwnerID, ComputerID, ProfileID string
	// Journal reserves each process, keeps its published result and reads
	// released output back.
	Journal repo.ProcessJournal
	// Observe selects the fixed physical workspace observer of an original
	// seal, for a cold read.
	Observe func(Seal) (client.ObservationWorkspace, error)
	Clock   port.Clock
	Timers  client.Timers
	// Gate returns a new, unshared Gate for one engine.
	Gate func() Gate
	// Lifetime is the backend lifetime: collection and publication of an
	// original child outlive every request.
	Lifetime context.Context
	// Filter projects audit text; nil makes audit text unavailable.
	Filter AuditScalarFilter
	// Codec measures audit details; nil withholds every text.
	Codec client.AuditCodec
	// Slots bounds the audit workers shared by command and terminal
	// projection.
	Slots chan struct{}
	// Valid accepts an operation or handle identifier.
	Valid func(string) bool
	// Retirement is the refusal a failed drain leaves on the ledger.
	Retirement func() error
}

// Connector is the connector process operations over one root's ledger.
type Connector struct{ d ConnectorDependencies }

// NewConnector returns the operations over d.
func NewConnector(d ConnectorDependencies) *Connector { return &Connector{d: d} }

// Slotted is the operations on one live slot. It is made for one request and
// never stored: the slot and the shell are what composition serves, never what a
// caller names.
type Slotted struct {
	c    *Connector
	slot capability.Slot
	// selected is the qualified shell producer of Shell, nil for none.
	selected capability.ShellSelection
}

// For binds the slot and the shell the operations of one request run on.
func For(c *Connector, slot capability.Slot, selected capability.ShellSelection) Slotted {
	return Slotted{c: c, slot: slot, selected: selected}
}

// Run is the self-test run an operation belongs to.
// It never weakens ordinary connector admission or grants process authority.
type Run struct {
	// Workspace is the run's one workspace.
	Workspace string
	// Owns reports, with the ledger Gate held, whether the run owns
	// admission now.
	Owns func() bool
	// Owner is the run the ledger record keeps.
	Owner *ledger.RunToken
}

// ready reports the operations' own ports.
func (c *Connector) ready() bool {
	return c != nil && c.d.Ledger != nil && c.d.Journal != nil && c.d.Claim != nil && c.d.Clock != nil && c.d.Timers != nil && c.d.Gate != nil && c.d.Valid != nil
}

// slot reports a ready slot of this root.
func (c *Connector) slot(slot capability.Slot) bool {
	return c.ready() && slot != nil && slot.Ready() && identifier(slot.ConnectionID()) && slot.Host().ProfileID == c.d.ProfileID
}

func (c *Connector) valid(id string) bool { return c != nil && c.d.Valid != nil && c.d.Valid(id) }

// SelectShell answers a producer's refusals in the terms of this service, which
// refusal gives. Without a producer there is none.
func SelectShell(selectLaunch capability.ShellSelection, refusal func(error) error) capability.ShellSelection {
	if selectLaunch == nil {
		return nil
	}
	return func(ctx context.Context, lease capability.Execution, in process.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		prepared, workspace, err := selectLaunch(ctx, lease, in)
		return prepared, workspace, refusal(err)
	}
}
