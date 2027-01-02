package connection

import (
	"context"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// lookPeriod is how often a waiting Watch looks at the owners' memory: a
// tunnel that ends by itself tells nobody.
const lookPeriod = 250 * time.Millisecond

// WatchResult is that state: the connector process with its session, whether
// somebody holds its slot or the authority, what the window says about an unknown file mark and
// about an earlier client, whether Farol is giving the saved connection back by
// itself, and the last recoveries. The settings carry the rest.
type WatchResult struct {
	Sequence uint64
	connector.Process
	OwnerStops uint64
	Step       connection.Step
	Outcome    Status
	Busy       bool
	Reserved   bool
	Folder     connector.FolderCheck
	Restoring  bool
	Earlier    connector.EarlierClient
	Reports    []connection.Reported
}

// Watch answers the shown state as soon as it is later than after,
// and the current one when the caller's time ends or this owner closes.
func (s *Capability) Watch(ctx context.Context, after uint64) *WatchResult {
	var ticks <-chan time.Time
	for {
		shown, changed, closed := s.look(ctx)
		if closed || shown.Sequence > after || ctx.Err() != nil {
			return shown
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

// look is what one look at the owners saw.
type look struct {
	connector.Process
	Busy      bool
	Reserved  bool
	Folder    connector.FolderCheck
	Restoring bool
	Earlier   connector.EarlierClient
	stops     uint64
	step      connection.Step
	outcome   Status
	reported  uint64
}

// look asks the owners and numbers what it saw where that is new. One look runs
// at a time, so that a later number is always of a later state. The owners are
// asked outside mu; changed was taken before the asking, so that what moves during
// it ends the wait.
func (s *Capability) look(ctx context.Context) (*WatchResult, <-chan struct{}, bool) {
	s.looking.Lock()
	defer s.looking.Unlock()
	s.mu.Lock()
	changed, launching := s.changed, s.launching
	s.mu.Unlock()
	seen := look{
		Process:  s.deps.Starts.State(),
		Busy:     s.deps.Slot.Busy(),
		Reserved: s.deps.Reservation.Changing(),
	}
	view := s.deps.Resume.View(context.WithoutCancel(ctx))
	seen.Folder, seen.Restoring = view.Check, view.Restoring
	if launching && !seen.Restoring {
		s.launched()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seen.stops = s.ownerStops
	seen.step, seen.outcome = s.phase, s.outcome
	seen.reported, seen.Earlier = s.reported, s.earlier()
	// A recovery gives the connection back by itself too.
	seen.Restoring = seen.Restoring || seen.Recovering && s.stopping == 0
	if s.sequence == 0 || seen != s.shown {
		s.sequence++
		s.shown = seen
	}
	return &WatchResult{
		Sequence:   s.sequence,
		OwnerStops: seen.stops,
		Step:       seen.step,
		Outcome:    seen.outcome,
		Process:    s.shown.Process,
		Busy:       s.shown.Busy,
		Reserved:   s.shown.Reserved,
		Folder:     s.shown.Folder,
		Restoring:  s.shown.Restoring,
		Earlier:    s.shown.Earlier,
		Reports:    slices.Clone(s.reports),
	}, changed, s.closed
}
