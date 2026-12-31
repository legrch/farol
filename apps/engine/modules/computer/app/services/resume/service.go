// Package resume is what Farol does by itself with the saved connection: at
// launch, after a command, after a delay over an unknown file mark. The desktop keeps the click, the display and the
// facts only it knows. Nothing is ever sent to ChatGPT.
//
// Each folder check before a plain resume must leave exactly its own write. The
// check of an unknown file mark is not held to that: after it the saved drained
// runtime decides, which stands only while no write moved the folders, the
// connector, its key or the owner's Stop.
//
// Runs happen one at a time, in order, on the service's one goroutine, which
// Close ends and joins. The owner's Stop does not wait its turn: it cancels the
// start of the run under way, and waits only while that run drains or starts.
//
// Lock order: mu guards what a run shares with the callers and is held over no
// port call. A run holds nothing of this service while it asks another owner; a
// quiet drain holds the authority reservation, then the connector's slot, then
// for a running connector the desktop's quiet, gives them back in the other
// order, and decides on what it reads under them. The quiet waits for nothing
// and is waited for by nothing.
//
// A start takes no hold here. It decides over the document as it then is, under
// its own admissions, and does not know the one the resume read: a write between
// the last read and the start is not seen. The owner's Stop and takeover, which
// must win, are told to this service and decided under mu with the start.
package resume

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Outcome is what one run came to.
type Outcome string

const (
	// started: the connector was given back.
	started Outcome = "started"
	// passed: the folder of an unknown file mark passed, and nothing was to
	// start.
	passed Outcome = "passed"
	// skipped: this run had nothing to do.
	skipped Outcome = "skipped"
	// waiting: something is busy; Farol looks again.
	waiting Outcome = "waiting"
	// checkFailed: the folder of the mark did not pass, or could not be stopped
	// for.
	checkFailed Outcome = "check-failed"
	// verificationRefused: a folder check before the start did not leave exactly
	// its own write.
	verificationRefused Outcome = "verification-refused"
	// startRefused: nothing was started.
	startRefused Outcome = "start-refused"
	// unknown: a check, a record or a start may have happened. It is not repeated.
	unknown Outcome = "unknown"
)

// Dependencies are the owners around the resume.
type Dependencies struct {
	Records   capability.ResumeRecords
	Checks    capability.ResumeChecks
	Connector capability.ResumeConnector
	Folders   capability.ResumeFolders
	Desktop   capability.ResumeDesktop
	// Changed says that what the window shows about a file mark moved. It never
	// blocks and never calls back. Nil tells nobody.
	Changed func()
	// Authority is the authority reservation as a connector start takes it, and
	// Slot the connector's one operation: the two holds of a quiet drain.
	// Neither refuses over a closed admission: the resume reads that under both.
	Authority capability.StartReservation
	Slot      capability.StartSlot
	Timers    client.Timers
	// BuildID is the build this process is.
	BuildID string
}

// ending is who ended a live connector, where that is known and no start used it
// up. A change of the authority or the window's folder flow may be given back; a
// Stop of the owner stands until he connects.
type ending uint8

const (
	byChange ending = iota + 1
	byOwner
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() { g <- struct{}{} }

func (g gate) unlock() { <-g }

// run is one turn of the queue. work is given the owner's Stops counted as the
// turn began, before anything was asked: one taken since refuses its start.
// outcome is read once done is closed.
type run struct {
	work    func(stops uint64) Outcome
	outcome Outcome
	done    chan struct{}
}

// Service is the one owner of what Farol does by itself with the connection.
type Service struct {
	deps Dependencies
	// ctx ends at Close and bounds every check and start.
	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	ended  chan struct{}

	// mu guards the fields to the next blank line.
	mu    gate
	queue []*run
	// observing: a look after a command is queued and not yet begun.
	observing bool
	// launch is what the launch fixed; nil before it.
	launch *LaunchCommand
	// part is the drain or start under way.
	part *part
	// stopping counts the owner's Stops under way, stops every one taken.
	stopping int
	stops    uint64
	// unsaved: the settings did not take the owner's last Stop. Farol starts
	// nothing by itself until they do, or the owner connects.
	unsaved bool
	// endedBy is who ended the last live connector of this engine.
	endedBy ending
	// superseded: the owner took the connector over before the launch resume.
	superseded        bool
	suspended, closed bool
	// suspensions counts the sleeps: a wait of an older count was interrupted,
	// though Wake may have come before the goroutine looked.
	suspensions uint64
	// shown is what the window says about the mark.
	shown connector.FolderCheck
	// givingBack: Farol itself still means to give the saved connection back. It
	// holds for the owner's Stops counted in givingBackStops.
	givingBack      bool
	givingBackStops uint64

	// The rest belongs to the service's goroutine.
	mark *mark
	// owed is a start that the connector's slot or a change of the authority
	// refused: nothing was sent, so it is asked again.
	owed func() Outcome
	// owedStops is the count of the owner's Stops the owed start was made under.
	owedStops uint64
	due       <-chan time.Time
	stopDue   func() bool
	// armed is the count of sleeps when the wait was armed.
	armed uint64
}

// New composes the owner and begins its goroutine, which Close ends.
func New(deps Dependencies) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{deps: deps, ctx: ctx, cancel: cancel, mu: make(gate, 1),
		wake: make(chan struct{}, 1), ended: make(chan struct{})}
	go s.serve()
	return s
}
