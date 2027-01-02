package supervise

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type RunDesktopResult struct {
	Code int
}

func (s *Service) RunDesktop(ctx context.Context) (*RunDesktopResult, error) {
	updater := s.deps.Updater
	child := s.desktop
	place := updater.Place()
	if !update.Enabled(place) {
		return &RunDesktopResult{Code: child.Run(func() {}).Code}, nil
	}
	if !update.Possible(place) {
		blocked := update.Status{State: update.Blocked}
		child.Tell(blocked)
		return &RunDesktopResult{Code: child.Run(func() { child.Tell(blocked) }).Code}, nil
	}
	checks, cancel := context.WithCancel(ctx)
	staged := make(chan bool, 1)
	orders := make(chan struct{}, 1)
	guard := gate.New()
	var latest update.Status
	tell := func(status update.Status) {
		guard.Lock()
		defer guard.Unlock()
		latest = status
		child.Tell(status)
	}
	tell(update.Status{State: update.Idle})
	asked := func() {
		// If a status is being published the caller already gets a reply.
		// Never queue a check behind a download, even if it ends immediately.
		select {
		case guard <- struct{}{}:
			defer guard.Unlock()
		default:
			return
		}
		if latest.State == update.Checking || latest.State == update.Ready {
			child.Tell(latest)
			return
		}
		select {
		case orders <- struct{}{}:
		default:
		}
	}
	first := s.deps.Clock.Now().Add(time.Minute)
	go func() {
		staged <- s.check(checks, first, orders, tell)
	}()
	ended := child.Run(asked)
	cancel()
	ready := <-staged
	if update.Install(ended, ready) {
		if err := updater.Install(ctx, update.Reopen(ended, ready)); err != nil {
			updater.Discard()
		}
	} else {
		updater.Discard()
	}
	return &RunDesktopResult{Code: ended.Code}, nil
}

func (s *Service) check(ctx context.Context, next time.Time, orders <-chan struct{}, tell func(update.Status)) bool {
	for {
		due, stop := s.deps.Timers.Timer(next.Sub(s.deps.Clock.Now()))
		select {
		case <-ctx.Done():
			stop()
			return false
		case <-orders:
		case <-due:
		}
		stop()
		if ctx.Err() != nil {
			return false
		}
		next = s.deps.Clock.Now().Add(24 * time.Hour)
		tell(update.Status{State: update.Checking})
		// The timer and an order may have become ready together.
		select {
		case <-orders:
			tell(update.Status{State: update.Checking})
		default:
		}
		status := s.lookup(ctx)
		if ctx.Err() != nil {
			return false
		}
		tell(status)
		if status.State == update.Ready {
			return true
		}
	}
}

func (s *Service) lookup(ctx context.Context) update.Status {
	var version string
	staged, err := s.deps.Updater.Check(ctx, func(candidate update.Release) bool {
		if !update.Newer(candidate, s.deps.Installed) {
			return false
		}
		version = candidate.Version
		return true
	})
	switch {
	case err != nil || staged && version == "":
		return update.Status{State: update.Failed}
	case staged:
		return update.Status{
			State:   update.Ready,
			Version: version,
		}
	default:
		return update.Status{State: update.Current}
	}
}

// NoUpdates is the updater of a launcher that ships no updates: its place
// enables none, so nothing is checked, staged or installed.
type NoUpdates struct{}

// Place is the place of an app with no update framework, feed or key.
func (NoUpdates) Place() update.Place {
	return update.Place{}
}

// Check stages nothing.
func (NoUpdates) Check(context.Context, func(update.Release) bool) (bool, error) {
	return false, nil
}

// Install has nothing to install.
func (NoUpdates) Install(context.Context, bool) error {
	return nil
}

// Discard has nothing to drop.
func (NoUpdates) Discard() {}
