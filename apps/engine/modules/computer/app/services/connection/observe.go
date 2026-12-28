package connection

import (
	"context"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Report is one recovery, numbered in the order they ended.
type Report struct {
	Sequence uint64
	connectiondomain.Report
}

// look is what one look at the owners saw.
type look struct {
	connector.Process
	Busy, Reserved bool
	Folder         connector.FolderCheck
	Restoring      bool
	Earlier        connector.EarlierClient
	reported       uint64
}

// WatchQuery asks for a state later than After.
type WatchQuery struct{ After uint64 }

// WatchResult is that state: the connector process with its session, whether
// somebody holds its slot or the authority, what the window says about an unknown file mark and
// about an earlier client, whether Farol is giving the saved connection back by
// itself, and the last recoveries. The settings carry the rest.
type WatchResult struct {
	Sequence uint64
	connector.Process
	Busy, Reserved bool
	Folder         connector.FolderCheck
	Restoring      bool
	Earlier        connector.EarlierClient
	Reports        []Report
}

// Watch answers the shown state as soon as it is later than the one asked about,
// and the current one when the caller's time ends or this service closes.
func (s *Service) Watch(ctx context.Context, query WatchQuery) (*WatchResult, error) {
	var ticks <-chan time.Time
	for {
		shown, changed, closed := s.look(ctx)
		if closed || shown.Sequence > query.After || ctx.Err() != nil {
			return shown, nil
		}
		if ticks == nil {
			var stop func()
			ticks, stop = s.deps.Timers.Ticker(lookPeriod)
			defer stop()
		}
		select {
		case <-changed:
		case <-ticks:
		case <-ctx.Done():
		}
	}
}

// look asks the owners and numbers what it saw where that is new. One look runs
// at a time, so that a later number is always of a later state. The owners are
// asked outside mu; changed was taken before the asking, so that what moves during
// it ends the wait.
func (s *Service) look(ctx context.Context) (*WatchResult, <-chan struct{}, bool) {
	s.looking.lock()
	defer s.looking.unlock()
	s.mu.lock()
	changed, launching := s.changed, s.launching
	s.mu.unlock()
	seen := look{Process: s.deps.Starts.State(), Busy: s.deps.Busy(), Reserved: s.deps.Taken()}
	seen.Folder, seen.Restoring = s.deps.Resume.View(context.WithoutCancel(ctx))
	if launching && !seen.Restoring {
		s.launched()
	}
	s.mu.lock()
	defer s.mu.unlock()
	seen.reported, seen.Earlier = s.reported, s.earlier()
	// A recovery gives the connection back by itself too.
	seen.Restoring = seen.Restoring || seen.Recovering && s.stopping == 0
	if s.sequence == 0 || seen != s.shown {
		s.sequence++
		s.shown = seen
	}
	return &WatchResult{Sequence: s.sequence, Process: s.shown.Process, Busy: s.shown.Busy,
		Reserved: s.shown.Reserved, Folder: s.shown.Folder, Restoring: s.shown.Restoring, Earlier: s.shown.Earlier,
		Reports: slices.Clone(s.reports)}, changed, s.closed
}

// move ends the waits: something may have changed.
func (s *Service) move() {
	s.mu.lock()
	defer s.mu.unlock()
	close(s.changed)
	s.changed = make(chan struct{})
}

// MovedCommand says that what the window shows about a file mark moved.
type MovedCommand struct{}

// MovedResult is its answer.
type MovedResult struct{}

// Moved ends the waits. It never blocks and asks nothing.
func (s *Service) Moved(context.Context, MovedCommand) (*MovedResult, error) {
	s.move()
	return &MovedResult{}, nil
}

// Event is one event of the host.
type Event string

const (
	Sleep   Event = "sleep"
	Wake    Event = "wake"
	Network Event = "network"
	// Sample asks for a check now.
	Sample Event = "sample"
)

// SignalCommand passes one event.
type SignalCommand struct{ Event Event }

// SignalResult is its answer. What a check found is told by Watch.
type SignalResult struct{}

// Signal tells the supervision and what Farol does by itself about the event. It
// waits for no check.
func (s *Service) Signal(ctx context.Context, command SignalCommand) (*SignalResult, error) {
	switch command.Event {
	case Sleep:
		s.deps.Starts.Signal(ctx, capability.ConnectionSuspended)
		s.deps.Resume.Suspend()
	case Wake:
		s.deps.Starts.Signal(ctx, capability.ConnectionResumed)
		s.deps.Resume.Wake()
		s.check()
	case Network, Sample:
		s.check()
	}
	return &SignalResult{}, nil
}

// supervise checks the transport on its timer until Close, and asks there about
// an earlier client that a Stop is owed over.
func (s *Service) supervise() {
	defer s.leave()
	times, stop := s.deps.Timers.Ticker(supervisionPeriod)
	defer stop()
	for {
		select {
		case <-times:
			if !s.followUp() {
				s.check()
			}
			s.takeWaited()
			s.askAgain()
		case <-s.ctx.Done():
			return
		}
	}
}

// failed has a transport that the owner's own check found failed looked at as
// soon as that can find anything.
func (s *Service) failed() {
	s.mu.lock()
	s.due = true
	s.mu.unlock()
	s.followUp()
}

// followUp begins the check that is owed, and says whether it did. A command that
// checks holds the slot until its end and is served until its answer, and a look
// finds nothing meanwhile: the check stays owed until the word that a command was
// answered, or the timer where that word is lost.
func (s *Service) followUp() bool {
	if s.deps.Busy() || s.deps.Desktop.Configuring() {
		return false
	}
	s.mu.lock()
	due := s.due
	s.due = false
	s.mu.unlock()
	if due {
		s.check()
	}
	return due
}

// check begins one check in the background. Beside one under way a second is
// begun, which its owner runs where the first is out of date; more add nothing.
func (s *Service) check() {
	s.mu.lock()
	defer s.mu.unlock()
	if s.closed || s.checks > 1 {
		return
	}
	s.checks++
	s.jobs++
	go func() {
		defer s.leave()
		reports := s.deps.Starts.Observe(s.ctx)
		s.takeWaited()
		s.mu.lock()
		s.checks--
		for _, report := range reports {
			s.reported++
			s.reports = append(s.reports, Report{Sequence: s.reported, Report: report})
		}
		s.reports = s.reports[max(len(s.reports)-maxReports, 0):]
		s.mu.unlock()
		s.move()
	}()
}
