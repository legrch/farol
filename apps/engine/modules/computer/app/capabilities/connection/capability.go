// Package connection is the life of the connection as the owner commands it and
// the window sees it: start and repair, saving the key and connecting, the three
// Stops, the events of the host, and what the window shows. It decides the order
// of the owners around one command; each effect stays with its owner: the
// connector's starts and stops (app/capabilities/start), what Farol does by itself
// (app/capabilities/resume), the key (app/capabilities/custody) and the authority's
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
// which guards this capability's own memory and is held over no port call.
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
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Status is what became of one command.
type Status = connector.RecordStatus

const (
	Done    = connector.RecordDone
	Refused = connector.RecordRefused
	Unknown = connector.RecordUnknown
)

// The code of the answers that no connector rule spells.
const (
	// codeUnavailable: the settings cannot be read, so nothing is judged.
	codeUnavailable = "SETTINGS_UNAVAILABLE"
)

// Records is the connector record as the commands use it.
type Records interface {
	Current(context.Context) *document.Object
	Stopped(context.Context, connector.Stop, time.Time) connector.Recorded
	// Settled publishes the stop of a runtime of unknown outcome, whose tunnel
	// client the asker knows to have ended.
	Settled(context.Context) connector.Recorded
}

// slot is the connector's slot, where no check begins that could send until the
// release of a Stop.
type slot interface{ Stop() (release func()) }

// desktop is what only the desktop knows, from memory.
type desktop interface {
	// Facts.Configuring reports a command of the window that was not answered
	// yet.
	Facts() host.Facts
}

// Dependencies are the owners around the connection.
type Dependencies struct {
	Records     Records
	Discovery   capability.ConnectionDiscovery
	Build       capability.ConnectionBuild
	Clients     capability.ConnectionClients
	Counters    capability.ConnectionCounters
	Health      capability.ConnectionHealth
	Starts      capability.ConnectionStarts
	Resume      capability.ConnectionResume
	Keys        capability.ConnectionKeys
	Reservation capability.KeyReservation
	// Folders is asked once before the start of a launch.
	Folders capability.LaunchFolders
	Slot    slot
	// Taken reports a holder of the reservation, Busy one of the slot.
	Taken, Busy func() bool
	// Earlier reports that a client this process does not own holds the client's
	// lock.
	Earlier func() bool
	Desktop desktop
	Timers  client.Timers
	// BuildID is the build this process is.
	BuildID string
	Now     func() time.Time
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() { g <- struct{}{} }

func (g gate) unlock() { <-g }

// Capability is the one owner of the commands of the connection.
type Capability struct {
	deps Dependencies
	// ctx ends at Close and bounds the checks.
	ctx    context.Context
	cancel context.CancelFunc
	// ended is closed once this owner is closed and the timer and the checks,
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
	stopping int
	// ownerStops counts Disconnects, including those refused or not saved.
	// A folder guide may only return a connection under its original count.
	ownerStops     uint64
	confirmedStops uint64
	starts         map[*begun]struct{}
	connecting     bool
	phase          connectiondomain.Step
	outcome        Status
	// spent says that the one launch is under way or was made; looks, that it still
	// looks at the folders; launching, that a start of it is still to come.
	spent, looks, launching bool
	// owed is the Stop still owed over an earlier client. waited says that an
	// answer of this run waited for one, and earlierClosed that it closed.
	owed                  *debt
	waited, earlierClosed bool
	// shown is what the last look saw and sequence its number; changed is closed
	// and replaced where something may have moved.
	shown    look
	sequence uint64
	changed  chan struct{}
	reports  []connectiondomain.Reported
	reported uint64
}

// New composes the owner and begins its timer, which Close ends.
func New(deps Dependencies) *Capability {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Capability{deps: deps, ctx: ctx, cancel: cancel, looking: make(gate, 1), mu: make(gate, 1), starts: map[*begun]struct{}{}, changed: make(chan struct{}), ended: make(chan struct{}), jobs: 1}
	go s.supervise()
	return s
}

// begun is one start of the owner. ctx ends with every Stop, and word, that it is
// his last one, with a Stop of his own alone.
type begun struct {
	ctx, word          context.Context
	cancel, contradict context.CancelFunc
	// ownerStops is captured under the same lock as registration. Every
	// Disconnect after this point withdraws ctx.
	ownerStops uint64
	// Only the newest window Stop registered before removal can settle this start.
	stop *verdict
}

// saved is the connector record as the settings now show it.
func (s *Capability) saved(ctx context.Context) (connector.Settings, bool) {
	shown := s.deps.Records.Current(ctx)
	if shown == nil {
		return connector.Settings{}, false
	}
	held, err := settings.Held(shown)
	return held, err == nil
}

// refusalOf is the code of a rule's answer, empty where it admits.
func refusalOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// withdraw ends every start of the owner under way. After a Stop of his own none
// of them is his last word any more. The caller holds mu.
func (s *Capability) withdraw(owners bool) { s.withdrawExcept(owners, nil) }
func (s *Capability) withdrawExcept(owners bool, keep *begun) {
	for start := range s.starts {
		if start == keep {
			continue
		}
		start.cancel()
		if owners {
			start.contradict()
		}
	}
}

// move ends the waits: something may have changed.
func (s *Capability) move() {
	s.mu.lock()
	defer s.mu.unlock()
	close(s.changed)
	s.changed = make(chan struct{})
}

func answered(answer capability.ConnectionAnswer) connectiondomain.Outcome {
	return connectiondomain.Outcome{Status: answer.Status, Code: answer.Code, RetryAt: answer.RetryAt, Attempt: answer.Attempt, Evidence: answer.Evidence,
		Gone: answer.Gone}
}

// guideAnswer is what a command of the folder flow is answered.
func guideAnswer(out connectiondomain.Outcome) capability.GuideOutcome {
	answer := capability.GuideOutcome{Status: "unknown", Code: out.Code}
	switch out.Status {
	case Done:
		answer.Status = "done"
		if out.Code != "" {
			answer.Status = "failed"
		}
	case Refused:
		answer.Status = "refused"
	}
	return answer
}
