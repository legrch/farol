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

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// outcome is what one run came to.
type outcome string

const (
	// started: the connector was given back.
	started outcome = "started"
	// passed: the folder of an unknown file mark passed, and nothing was to
	// start.
	passed outcome = "passed"
	// skipped: this run had nothing to do.
	skipped outcome = "skipped"
	// waiting: something is busy; Farol looks again.
	waiting outcome = "waiting"
	// checkFailed: the folder of the mark did not pass, or could not be stopped
	// for.
	checkFailed outcome = "check-failed"
	// verificationRefused: a folder check before the start did not leave exactly
	// its own write.
	verificationRefused outcome = "verification-refused"
	// startRefused: nothing was started.
	startRefused outcome = "start-refused"
	// unknown: a check, a record or a start may have happened. It is not repeated.
	unknown outcome = "unknown"
)

// Deps are the owners around the resume.
type Deps struct {
	Records capabilityport.ResumeRecords
	// Checks records what became of one folder's check. The resume only
	// withdraws one.
	Checks    capabilityport.SettingsRecord
	Connector capabilityport.ResumeConnector
	Folders   capabilityport.ResumeFolders
	Desktop   capabilityport.ResumeDesktop
	// Connection says that what the window shows about a file mark moved. It never
	// blocks and never calls back. Nil tells nobody.
	Connection capabilityport.ConnectionEvents
	// Authority is the authority reservation as a connector start takes it, and
	// Slot the connector's one operation: the two holds of a quiet drain.
	// Neither refuses over a closed admission: the resume reads that under both.
	Authority capabilityport.StartReservation
	Slot      capabilityport.StartSlot
	Timers    clientport.Timers
	// BuildID is the build this process is.
	BuildID string
	// Now stamps the stop Farol records itself.
	Now func() time.Time
}

// ending is who ended a live connector, where that is known and no start used it
// up. A change of the authority or the window's folder flow may be given back; a
// Stop of the owner stands until he connects.
type ending uint8

const (
	byChange ending = iota + 1
	byOwner
)

// run is one turn of the queue. work is given the owner's Stops counted as the
// turn began, before anything was asked: one taken since refuses its start.
// outcome is read once done is closed.
type run struct {
	work    func(stops uint64) outcome
	outcome outcome
	done    chan struct{}
}

// part is the drain or start of the run under way: the only thing an owner's
// Stop waits for.
type part struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// begin opens the part and answers its end. The caller holds mu.
func (s *Capability) begin(cancel context.CancelFunc) func() {
	opened := &part{
		cancel: cancel,
		done:   make(chan struct{}),
	}
	s.part = opened
	return func() {
		s.mu.Lock()
		s.part = nil
		s.mu.Unlock()
		close(opened.done)
	}
}

var (
	_ capabilityport.ConnectionResume = (*Capability)(nil)
	_ capabilityport.GuideResume      = (*Capability)(nil)
)

// Capability is the one owner of what Farol does by itself with the connection.
type Capability struct {
	deps Deps
	// ctx ends at Close and bounds every check and start.
	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	ended  chan struct{}

	// mu guards the fields to the next blank line.
	mu    gate.Lock
	queue []*run
	// observing: a look after a command is queued and not yet begun.
	observing bool
	// launch is what the launch fixed; nil before it.
	launch *capabilityport.ConnectionLaunch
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
	superseded bool
	suspended  bool
	closed     bool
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
	owed func() outcome
	// owedStops is the count of the owner's Stops the owed start was made under.
	owedStops uint64
	due       <-chan time.Time
	stopDue   func() bool
	// armed is the count of sleeps when the wait was armed.
	armed uint64
}

// New composes the owner and begins its goroutine, which Close ends.
func New(deps Deps) *Capability {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Capability{
		deps:   deps,
		ctx:    ctx,
		cancel: cancel,
		mu:     gate.New(),
		wake:   make(chan struct{}, 1),
		ended:  make(chan struct{}),
	}
	go s.serve()
	return s
}

func (s *Capability) serve() {
	defer close(s.ended)
	for {
		s.mu.Lock()
		if s.closed {
			queued := s.queue
			s.queue = nil
			s.mu.Unlock()
			s.disarm()
			for _, left := range queued {
				left.outcome = skipped
				close(left.done)
			}
			return
		}
		suspended, stops, slept := s.suspended, s.stops, s.suspensions
		var next *run
		if !suspended && len(s.queue) > 0 {
			next, s.queue = s.queue[0], s.queue[1:]
		}
		s.mu.Unlock()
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
			s.mu.Lock()
			held, stops := s.suspended || s.closed || s.armed != s.suspensions, s.stops
			s.mu.Unlock()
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

func (s *Capability) arm() {
	s.mu.Lock()
	s.armed = s.suspensions
	s.mu.Unlock()
	s.due, s.stopDue = s.deps.Timers.Timer(connector.ReverifyDelay)
}

func (s *Capability) disarm() {
	if s.stopDue != nil {
		s.stopDue()
	}
	s.due, s.stopDue = nil, nil
}

func (s *Capability) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// enqueue takes a turn for work, or answers nil once Close was taken. The
// caller holds mu.
func (s *Capability) enqueue(work func(uint64) outcome) *run {
	if s.closed {
		return nil
	}
	next := &run{
		work: work,
		done: make(chan struct{}),
	}
	s.queue = append(s.queue, next)
	s.poke()
	return next
}

// await waits for one turn. Ending ctx ends the waiting, not the run.
func await(ctx context.Context, turn *run) (outcome, error) {
	if turn == nil {
		return skipped, nil
	}
	select {
	case <-turn.done:
		return turn.outcome, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (s *Capability) current() *document.Object {
	return s.deps.Records.Current(s.ctx)
}

// succeeded reports a command that did what it was asked.
func succeeded(status connector.RecordStatus, code string) bool {
	return status == connector.RecordDone && code == ""
}

// observe queues one look, unless one already waits.
func (s *Capability) observe() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.launch == nil || s.observing {
		return
	}
	s.observing = s.enqueue(func(stops uint64) outcome {
		s.mu.Lock()
		s.observing = false
		s.mu.Unlock()
		return s.again(stops)
	}) != nil
}

// intend publishes, after a turn, whether Farol still means to give the saved
// connection back: it holds a refused start to ask again, or the check of a file
// mark keeps one back. On the service's goroutine.
func (s *Capability) intend(stops uint64) {
	switch {
	case s.owed != nil:
		s.restores(true, s.owedStops)
	default:
		s.restores(s.marking(), stops)
	}
}

// restores sets what View answers. The watch of the connection looks by itself,
// so nobody is told.
func (s *Capability) restores(restoring bool, stops uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.givingBack, s.givingBackStops = restoring, stops
}

// intends reports that Farol itself still means to give the saved connection
// back. The caller holds mu.
func (s *Capability) intends() bool {
	return s.givingBack && s.givingBackStops == s.stops && s.stopping == 0 && !s.unsaved && !s.closed
}

// present is the document while it is still the one the caller decided on, nil
// otherwise.
func (s *Capability) present(decided *document.Object) *document.Object {
	if held := s.current(); held != nil && held.Count("revision") == decided.Count("revision") {
		return held
	}
	return nil
}
