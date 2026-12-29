package connection

import (
	"context"
	"slices"
	"time"

	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// WatchQuery asks for a state later than After.
type WatchQuery struct{ After uint64 }

// WatchResult is that state: the connector process with its session, whether
// somebody holds its slot or the authority, what the window says about an unknown file mark and
// about an earlier client, whether Farol is giving the saved connection back by
// itself, and the last recoveries. The settings carry the rest.
type WatchResult struct {
	Sequence uint64
	connector.Process
	OwnerStops     uint64
	Step           Step
	Outcome        Status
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
	stops          uint64
	step           Step
	outcome        Status
	reported       uint64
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
	seen.stops = s.ownerStops
	seen.step, seen.outcome = s.phase, s.outcome
	seen.reported, seen.Earlier = s.reported, s.earlier()
	// A recovery gives the connection back by itself too.
	seen.Restoring = seen.Restoring || seen.Recovering && s.stopping == 0
	if s.sequence == 0 || seen != s.shown {
		s.sequence++
		s.shown = seen
	}
	return &WatchResult{Sequence: s.sequence, OwnerStops: seen.stops, Step: seen.step, Outcome: seen.outcome, Process: s.shown.Process, Busy: s.shown.Busy,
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
