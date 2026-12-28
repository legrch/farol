// Package resume is what Farol does by itself with the saved connection: at
// launch, after a command, after a delay over an unknown file mark and after an
// update that was called off. The desktop keeps the click, the display and the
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
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Outcome is what one run came to.
type Outcome string

const (
	// Started: the connector was given back.
	Started Outcome = "started"
	// Passed: the folder of an unknown file mark passed, and nothing was to
	// start.
	Passed Outcome = "passed"
	// Skipped: this run had nothing to do.
	Skipped Outcome = "skipped"
	// Waiting: something is busy; Farol looks again.
	Waiting Outcome = "waiting"
	// CheckFailed: the folder of the mark did not pass, or could not be stopped
	// for.
	CheckFailed Outcome = "check-failed"
	// VerificationRefused: a folder check before the start did not leave exactly
	// its own write.
	VerificationRefused Outcome = "verification-refused"
	// StartRefused: nothing was started.
	StartRefused Outcome = "start-refused"
	// Unknown: a check, a record or a start may have happened. It is not repeated.
	Unknown Outcome = "unknown"
)

// Dependencies are the owners around the resume.
type Dependencies struct {
	Records   capability.ResumeRecords
	Checks    capability.ResumeChecks
	Connector capability.ResumeConnector
	Folders   capability.ResumeFolders
	Desktop   capability.ResumeDesktop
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

func (g gate) lock()   { g <- struct{}{} }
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
	// given is the revision of the called-off drain already answered.
	given uint64
}

// New composes the owner and begins its goroutine, which Close ends.
func New(deps Dependencies) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{deps: deps, ctx: ctx, cancel: cancel, mu: make(gate, 1),
		wake: make(chan struct{}, 1), ended: make(chan struct{})}
	go s.serve()
	return s
}

func (s *Service) serve() {
	defer close(s.ended)
	for {
		s.mu.lock()
		if s.closed {
			queued := s.queue
			s.queue = nil
			s.mu.unlock()
			s.disarm()
			for _, left := range queued {
				left.outcome = Skipped
				close(left.done)
			}
			return
		}
		suspended, stops, slept := s.suspended, s.stops, s.suspensions
		var next *run
		if !suspended && len(s.queue) > 0 {
			next, s.queue = s.queue[0], s.queue[1:]
		}
		s.mu.unlock()
		if next != nil {
			next.outcome = next.work(stops)
			s.intend(stops)
			close(next.done)
			continue
		}
		// A wait that a sleep interrupted begins again in full.
		if suspended || s.armed != slept {
			s.disarm()
		}
		if !suspended && s.due == nil && (s.owed != nil || s.mark != nil && s.mark.pause != nil) {
			s.arm()
		}
		select {
		case <-s.wake:
		case <-s.due:
			s.due, s.stopDue = nil, nil
			s.mu.lock()
			held, stops := s.suspended || s.closed || s.armed != s.suspensions, s.stops
			s.mu.unlock()
			if !held {
				if s.mark != nil {
					s.mark.pause = nil
				}
				s.again(stops)
				s.intend(stops)
			}
		}
	}
}

func (s *Service) arm() {
	s.mu.lock()
	s.armed = s.suspensions
	s.mu.unlock()
	s.due, s.stopDue = s.deps.Timers.Timer(connector.ReverifyDelay)
}

func (s *Service) disarm() {
	if s.stopDue != nil {
		s.stopDue()
	}
	s.due, s.stopDue = nil, nil
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// enqueue takes a turn for work, or answers nil once Close was taken. The
// caller holds mu.
func (s *Service) enqueue(work func(uint64) Outcome) *run {
	if s.closed {
		return nil
	}
	next := &run{work: work, done: make(chan struct{})}
	s.queue = append(s.queue, next)
	s.poke()
	return next
}

// await waits for one turn. Ending ctx ends the waiting, not the run.
func await(ctx context.Context, turn *run) (Outcome, error) {
	if turn == nil {
		return Skipped, nil
	}
	select {
	case <-turn.done:
		return turn.outcome, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (s *Service) current() *document.Object { return s.deps.Records.Current(s.ctx) }

// succeeded reports a command that did what it was asked.
func succeeded(answer capability.ResumeAnswer) bool {
	return answer.Status == capability.RecordDone && answer.Code == ""
}

// intend publishes, after a turn, whether Farol still means to give the saved
// connection back: it holds a refused start to ask again, or the check of a file
// mark keeps one back. On the service's goroutine.
func (s *Service) intend(stops uint64) {
	switch {
	case s.owed != nil:
		s.restores(true, s.owedStops)
	default:
		s.restores(s.marking(), stops)
	}
}

// restores sets what View answers. The watch of the connection looks by itself,
// so nobody is told.
func (s *Service) restores(restoring bool, stops uint64) {
	s.mu.lock()
	defer s.mu.unlock()
	s.givingBack, s.givingBackStops = restoring, stops
}

// intends reports that Farol itself still means to give the saved connection
// back. The caller holds mu.
func (s *Service) intends() bool {
	return s.givingBack && s.givingBackStops == s.stops && s.stopping == 0 && !s.unsaved && !s.closed
}

// ViewQuery asks what the window says about the saved connection and about an
// unknown file mark.
type ViewQuery struct{}

// ViewResult is its answer. Check is empty where no mark is saved. Restoring
// says that Farol gives the saved connection back by itself: a run is about to,
// waits to, or checks the folder first.
type ViewResult struct {
	Check     connector.FolderCheck
	Restoring bool
}

// View answers from the saved document and what the last turn left, and waits
// for no run.
func (s *Service) View(ctx context.Context, _ ViewQuery) (*ViewResult, error) {
	held := s.deps.Records.Current(ctx)
	marked := held != nil && held.Flag("setup.computer.outcomeUnknown")
	s.mu.lock()
	defer s.mu.unlock()
	seen := &ViewResult{Restoring: s.intends()}
	switch {
	case !marked:
	case s.shown == "":
		seen.Check = connector.CheckingFolder
	default:
		seen.Check = s.shown
	}
	return seen, nil
}

// IdleQuery asks to wait for the runs queued so far.
type IdleQuery struct{}

// IdleResult says that they ended, or that the service closed.
type IdleResult struct{}

// Idle returns once every run queued before it has ended.
func (s *Service) Idle(ctx context.Context, _ IdleQuery) (*IdleResult, error) {
	s.mu.lock()
	turn := s.enqueue(func(uint64) Outcome { return Skipped })
	s.mu.unlock()
	if _, err := await(ctx, turn); err != nil {
		return nil, err
	}
	return &IdleResult{}, nil
}

// SuspendCommand says the machine goes to sleep.
type SuspendCommand struct{}

// SuspendResult is its answer.
type SuspendResult struct{}

// Suspend holds every run and wait until Wake. A run under way goes on.
func (s *Service) Suspend(context.Context, SuspendCommand) (*SuspendResult, error) {
	s.mu.lock()
	s.suspended = true
	s.suspensions++
	s.mu.unlock()
	s.poke()
	return &SuspendResult{}, nil
}

// WakeCommand says the machine woke.
type WakeCommand struct{}

// WakeResult is its answer.
type WakeResult struct{}

// Wake lets the held runs and waits go on.
func (s *Service) Wake(context.Context, WakeCommand) (*WakeResult, error) {
	s.mu.lock()
	s.suspended = false
	s.mu.unlock()
	s.poke()
	return &WakeResult{}, nil
}

// CloseCommand ends the service.
type CloseCommand struct{}

// CloseResult says that nothing of it is left running.
type CloseResult struct{}

// Close ends every wait, cancels the check or start under way and joins the
// goroutine; a drain under way is finished first. No run starts after it. It may
// be called again. Ending ctx ends the waiting, not the close.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	// Closed and cancelled are one step: whoever takes mu and finds the service
	// closed finds the start under way already cancelled. Cancelling calls
	// nothing that takes mu.
	s.mu.lock()
	s.closed = true
	s.cancel()
	s.mu.unlock()
	s.poke()
	select {
	case <-s.ended:
		return &CloseResult{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
