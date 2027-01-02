// Package start owns the start of the connector, its repair, the recovery of a
// lost transport and the supervision that decides one. One command runs the
// whole sequence to its recorded end. Every answer is done, refused (nothing was
// sent or written) or unknown, which also covers a start that failed after it
// had an effect: the code says how it ended. Nothing is retried by itself.
// Two refusals come after a write. An automatic start over a released stop first
// saves the stop of a runtime that an earlier run left saved as running: that
// sends nothing, and the start is still one that never ran. A recovery refused
// for the starts made lately has already stopped the lost connector and recorded
// that: only its new start is not sent.
//
// Cancelling a command, or withdraw, ends the waiting and not the ownership:
// what was dispatched gets a context the cancellation does not end and is waited
// for within its owner's bound. What it came to is recorded, save for a
// withdrawn start that did not end ready: the Stop that withdrew it decides
// closure.
//
// It is also the one owner of every stop of the connector (turn.go): a repair,
// a recovery, a drain, an original stop, the owner's Stop and Quit run the same
// ordered halt, one at a time. A change of the authority which finds no tunnel
// running raises the lifecycle's Stop under the same turn.
//
// It writes the connector's rows of the operations log: of a start or a repair
// that is its own command, of the owner's Stop, a drain's, Quit's and a
// recovery's halt, and of each change of the running connector's health.
//
// One start runs at a time, under the reservation of the authority owner and
// the connector's one slot; a second is refused at once, and so is every start
// while the ordinary Stop runs. The order is the reservation, then the slot,
// neither ever waited for, then the turn of a halt, then one at a time the locks
// of the ports: the settings owner's turn, the stop journal's, the lifecycle's,
// the session's, the tunnel's, the key's, the receipt's or the operations log's.
// The turn is waited for: the Stop takes it with no hold, and waits inside it for
// the start under way, so whatever a start asks of it gives up once the start is
// withdrawn. mu guards this capability's own memory and is held across no port call.
// No lock is held over an effect except the slot and the turn.
package start

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// The codes of the answers that no connector rule spells.
const (
	codeUnavailable  = "SETTINGS_UNAVAILABLE"
	codeWrite        = "SETTINGS_WRITE_FAILED"
	codeAppUnknown   = "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
	codeStopRequired = "CONNECTOR_STOP_REQUIRED"
	// The authority's word for an original stop that this core cannot finish.
	codeStopUnfinished = "AUTHORITY_STOP_UNFINISHED"
)

// errStopUnconfirmed answers a halt which did not end confirmed.
var errStopUnconfirmed = errors.New(string(domain.ErrConnectorStopUnconfirmed))

var (
	_ capabilityport.ConnectionStarts = (*Capability)(nil)
	_ capabilityport.ResumeConnector  = (*Capability)(nil)
	_ capabilityport.ConnectorProcess = (*Capability)(nil)
	_ capabilityport.AuthorityStarts  = (*Capability)(nil)
)

// Deps are the owners around a start.
type Deps struct {
	Records     capabilityport.StartRecords
	Reservation capabilityport.StartReservation
	Slot        capabilityport.StartSlot
	Stops       capabilityport.StartStops
	Lifecycle   capabilityport.StartLifecycle
	Session     capabilityport.StartSession
	Tunnel      capabilityport.StartTunnel
	Samples     capabilityport.StartSamples
	Keys        capabilityport.StartKeys
	Desktop     capabilityport.StartDesktop
	// Recovery is what this launch concluded of the execution fence; nil
	// concludes nothing.
	Recovery capabilityport.LaunchRecovery
	// MCP is the server the tunnel client is configured to run. Each start names
	// its own launch contract.
	MCP clientport.TunnelMCP
	// Root names the tunnel directory once the desktop has identified the host.
	Root func() (string, bool)
	// Held reports that a client, or what it started, holds the client's lock.
	// It looks once, waits for nothing and signals nothing. Nil cannot tell.
	Held func(root string) bool
	// Log takes the rows of the operations log about the connector.
	Log capabilityport.OperationsLog
	// Shipped answers the tunnel client this app carries, to which a saved choice
	// that differs is rebound. It answers nil where a test fixture chooses the
	// client, and may be nil itself then.
	Shipped func() *tunnel.Executable
	// BuildID is the build this process is.
	BuildID string
	Now     func() time.Time
	// NewID names a runtime and an open.
	NewID func() string
	// RowID names the lifecycle of a row of the operations log. It is not NewID:
	// writing a row takes no name from the runtimes and the opens.
	RowID func() string
	// Wait is a timer, injected because this layer reads no clock of its own.
	Wait func(context.Context, time.Duration) error
}

// Capability is the one owner of a start of the connector.
type Capability struct {
	deps Deps
	// mu guards the rest.
	mu gate.Lock
	// running is the start or recovery under way and stop the ordinary Stop.
	// begun counts the attempts of the first; acted is the count of the latest
	// that sent or wrote something. waited is the count of a resume's start or a
	// recovery that only waited for an earlier client, until it is taken.
	running *underway
	stop    *stopping
	begun   uint64
	acted   uint64
	waited  uint64
	// lost says that an unknown runtime could not be recorded: no later start of
	// this process may read the settings as clean.
	lost bool
	// spent is the session which a start left open over a client that is gone.
	// Only the attempt under way reads and writes it.
	spent identity.Binding
	// gaveUp says that the last lost connector was not started again, having
	// been lost too often. A start or a Stop asked since speaks for itself.
	gaveUp bool
	// abandoned says that the pipe to the desktop ended, with or without a Quit
	// before it.
	abandoned bool
	// left ends the rows of withdrawn starts that await a halt, and closes counts
	// the signals which closed this capability.
	left   []func(halting)
	closes int
	// unproven says that the last whole halt of this process, or its Stop of an
	// idle connector, was not confirmed. A Stop that could not be marked leaves
	// nothing for the lifecycle to tell.
	unproven bool
	// The supervision: its counting, the check under way with the epoch it began
	// in, whether one more is owed, and what a sleeping recovery waits on.
	supervision connector.Supervision
	// succeeds says that the next automatic start is made in the place of one
	// that a lost core ran: it counts as the recovery of a lost connector does.
	succeeds   bool
	checking   chan struct{}
	checkingAt connector.Epoch
	again      bool
	wake       chan struct{}
	// turn admits one halt at a time.
	turn gate.Lock
	// told is what the log was last told of the connector's health.
	last healthTold
}

type underway struct {
	cancel context.CancelFunc
	done   chan struct{}
	// recovers says that this attempt is the recovery of a lost transport.
	recovers bool
	// halted is what the latest halt since the client was sent came to, none as 0.
	halted halting
}

// New composes the owner. Nothing is read or written.
func New(deps Deps) *Capability {
	return &Capability{
		deps: deps,
		mu:   gate.New(),
		turn: gate.New(),
		wake: make(chan struct{}),
		last: healthTold{gate: gate.New()},
	}
}

// begin registers the one attempt, before it is admitted, so that withdraw
// finds it; false where there is one, or the ordinary Stop runs. The returned
// function ends it.
func (s *Capability) begin(ctx context.Context) (*attempt, func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running != nil || s.stop != nil {
		return nil, nil, false
	}
	own, cancel := context.WithCancel(ctx)
	run := &underway{
		cancel: cancel,
		done:   make(chan struct{}),
	}
	s.running = run
	s.gaveUp = false
	s.begun++
	begun := &attempt{
		s:    s,
		ctx:  own,
		kept: context.WithoutCancel(ctx),
		nth:  s.begun,
	}
	return begun, func() {
		s.mu.Lock()
		s.running = nil
		if begun.effected {
			s.acted = begun.nth
		}
		s.mu.Unlock()
		cancel()
		close(run.done)
	}, true
}

// unheard reports that the desktop is gone: no answer of it comes any more.
func (s *Capability) unheard() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.abandoned
}

func (s *Capability) starting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running != nil
}

// recovery marks the attempt under way, its caller's own, as a recovery.
func (s *Capability) recovery() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running.recovers = true
}

func (s *Capability) recovering() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running != nil && s.running.recovers && s.stop == nil
}

func (s *Capability) keepsStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gaveUp
}

func (s *Capability) restarts() connector.Restarts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.supervision.Restarts()
}

func (s *Capability) lose() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lost = true
}

// unresolved reports an earlier effect whose outcome nothing recorded or ended.
func (s *Capability) unresolved() bool {
	return s.deps.Tunnel.State().Unresolved || s.unrecorded()
}

func (s *Capability) unrecorded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lost
}

// held is the connector record of the shown document, false where none is.
func (s *Capability) held(ctx context.Context) (connector.Settings, *document.Object, bool) {
	shown := s.deps.Records.Current(ctx)
	if shown == nil {
		return connector.Settings{}, nil, false
	}
	record, err := settings.Held(shown)
	if err != nil {
		return connector.Settings{}, nil, false
	}
	return record, shown, true
}

func answer(status connector.RecordStatus, code string) capabilityport.ConnectionAnswer {
	return capabilityport.ConnectionAnswer{
		Status: status,
		Code:   code,
	}
}

func refused(code domain.ConnectorRefusal) capabilityport.ConnectionAnswer {
	return answer(connector.RecordRefused, string(code))
}

// fence is what the launch recovery of the execution fence left.
func (s *Capability) fence() *connector.FenceRecovery {
	if s.deps.Recovery == nil {
		return nil
	}
	return s.deps.Recovery.Fence()
}
