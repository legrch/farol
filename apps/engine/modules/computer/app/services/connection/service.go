// Package connection is the life of the connection as the owner commands it and
// the window sees it: start and repair, saving the key and connecting, the three
// Stops, the events of the host, and what the window shows. It decides the order
// of the owners around one command; each effect stays with its owner: the
// connector's starts and stops (app/services/start), what Farol does by itself
// (app/services/resume), the key (app/services/custody) and the authority's
// reservation (app/services/authority).
//
// Until the desktop pushed its facts, and once it closed admission, nothing is
// started. An answer is done, refused (provably nothing happened) or unknown;
// nothing is retried here.
//
// It checks the running transport on a timer and after an event of the host. The
// checks are its own goroutines, which Close joins.
//
// Lock order: looking, which is held over the questions of one look, before mu,
// which guards this service's own memory and is held over no port call.
// The reservation of saving and connecting is only tried, never waited for.
package connection

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Status is what became of one command.
type Status = connector.RecordStatus

const (
	Done    = connector.RecordDone
	Refused = connector.RecordRefused
	Unknown = connector.RecordUnknown
)

// The codes of the answers that no connector rule spells.
const (
	codeStep    = "CONNECTOR_SETUP_STEP_UNCONFIRMED"
	codeReceipt = "CONNECTOR_ATTACHMENT_INVALID"
	// codeUnavailable: the settings cannot be read, so nothing is judged.
	codeUnavailable = "SETTINGS_UNAVAILABLE"
)

const (
	// supervisionPeriod is the time between two checks of a running transport.
	supervisionPeriod = 30 * time.Second
	// lookPeriod is how often a waiting Watch looks at the owners' memory: a
	// tunnel that ends by itself tells nobody.
	lookPeriod = 250 * time.Millisecond
	// maxReports is how many recoveries are kept for the window.
	maxReports = 8
)

// Records is the connector record as the commands use it.
type Records interface {
	Current(context.Context) *document.Object
	Stopped(context.Context, connector.Stop, time.Time) connector.Recorded
	// Settled publishes the stop of a runtime of unknown outcome, whose tunnel
	// client the asker knows to have ended.
	Settled(context.Context) connector.Recorded
}

// Receipts is the launch root's verification receipt as a Stop removes it.
type Receipts interface{ Clear(context.Context) error }

// Slot is the connector's slot, where no check begins that could send until the
// release of a Stop.
type Slot interface{ Stop() (release func()) }

// Desktop is what only the desktop knows, from memory.
type Desktop interface {
	Closed() bool
	// Quitting is a Closed that never ends.
	Quitting() bool
	// Configuring reports a command of the window that was not answered yet.
	Configuring() bool
}

// Dependencies are the owners around the connection.
type Dependencies struct {
	Records     Records
	Starts      capability.ConnectionStarts
	Resume      capability.ConnectionResume
	Keys        capability.ConnectionKeys
	Reservation capability.KeyReservation
	// Folders is asked once before the start of a launch.
	Folders capability.LaunchFolders
	Slot    Slot
	// Taken reports a holder of the reservation, Busy one of the slot.
	Taken, Busy func() bool
	// Earlier reports that a client this process does not own holds the client's
	// lock.
	Earlier  func() bool
	Receipts Receipts
	Desktop  Desktop
	// CommandsEnded waits until every command of the connector has ended, and is
	// false where that is not known within the time or as ctx is over.
	CommandsEnded func(ctx context.Context, within time.Duration) bool
	Timers        client.Timers
	// BuildID is the build this process is.
	BuildID string
	Now     func() time.Time
	// NewID names one update's drain.
	NewID func() string
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// Service is the one owner of the commands of the connection.
type Service struct {
	deps Dependencies
	// ctx ends at Close and bounds the checks.
	ctx    context.Context
	cancel context.CancelFunc
	// ended is closed once this service is closed and the timer and the checks,
	// which jobs counts, are over.
	ended chan struct{}

	// looking is held by the one look under way, also while it asks the owners.
	// It is taken before mu.
	looking gate

	// mu guards the rest.
	mu     gate
	closed bool
	jobs   int
	// checks counts the checks under way: one runs, one more is owed.
	checks int
	// due is one check owed over a transport that the owner's own check found
	// failed.
	due bool
	// stopping counts the Stops under way, starts holds the withdrawal of each
	// start of the owner under way, and connecting says that one of them is a
	// save-and-connect.
	stopping   int
	starts     map[*begun]struct{}
	connecting bool
	// spent says that the one launch is under way or was made; looks, that it still
	// looks at the folders; launching, that a start of it is still to come.
	spent, looks, launching bool
	// drain is the newest update's drain, under its name.
	drain   *capability.ConnectionDrain
	drained string
	// owed is the Stop still owed over an earlier client. waited says that an
	// answer of this run waited for one, and earlierClosed that it closed.
	owed                  *debt
	waited, earlierClosed bool
	// shown is what the last look saw and sequence its number; changed is closed
	// and replaced where something may have moved.
	shown    look
	sequence uint64
	changed  chan struct{}
	reports  []Report
	reported uint64
}

// New composes the owner and begins its timer, which Close ends.
func New(deps Dependencies) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{deps: deps, ctx: ctx, cancel: cancel, looking: make(gate, 1), mu: make(gate, 1), starts: map[*begun]struct{}{}, changed: make(chan struct{}), ended: make(chan struct{}), jobs: 1}
	go s.supervise()
	return s
}

// Outcome is the answer to one command.
type Outcome struct {
	Status Status
	Code   string
	// RetryAt is when a start refused for the number made lately is admitted again.
	RetryAt  time.Time
	Attempt  *connectiondomain.Attempt
	Evidence *connectiondomain.Evidence
	// Gone: the client of a start is proven gone, and that is recorded.
	Gone bool
}

func refused(code connector.Refusal) Outcome { return Outcome{Status: Refused, Code: string(code)} }

func answered(answer capability.ConnectionAnswer) Outcome {
	return Outcome{Status: answer.Status, Code: answer.Code, RetryAt: answer.RetryAt, Attempt: answer.Attempt, Evidence: answer.Evidence,
		Gone: answer.Gone}
}

// leave ends one goroutine of this service. The timer leaves only after a close,
// and a check is begun by none after it, so the last to leave is the last.
func (s *Service) leave() {
	s.mu.lock()
	defer s.mu.unlock()
	if s.jobs--; s.jobs == 0 {
		close(s.ended)
	}
}

// AbandonCommand says that the pipe to the desktop ended.
type AbandonCommand struct{}

// AbandonResult is its answer.
type AbandonResult struct{}

// Abandon is the desktop gone, with or without a Quit of its own: no start sends
// anything more, and a client that is not ready is waited for no longer. A write
// of the client's profile that is under way is still waited for. It waits for
// nothing itself.
func (s *Service) Abandon(ctx context.Context, _ AbandonCommand) (*AbandonResult, error) {
	s.deps.Starts.Signal(ctx, capability.ConnectionAbandoned)
	return &AbandonResult{}, nil
}

// CloseCommand ends the service.
type CloseCommand struct{}

// CloseResult says that nothing of it is left running.
type CloseResult struct{}

// Close ends every wait and check, closes what Farol does by itself and joins
// both. It stops no connector. Ending ctx ends the waiting, not the close.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	s.mu.lock()
	s.closed, s.due = true, false
	s.withdraw(false)
	s.mu.unlock()
	s.cancel()
	s.move()
	s.deps.Starts.Signal(context.WithoutCancel(ctx), capability.ConnectionClosed)
	err := s.deps.Resume.Close(ctx)
	select {
	case <-s.ended:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	return &CloseResult{}, nil
}
