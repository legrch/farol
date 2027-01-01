package supervise

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type RunCommand struct{}

type RunResult struct {
	Code int
}

func (s *Service) Run(ctx context.Context, _ RunCommand) (*RunResult, error) {
	updater := s.deps.Updater
	if updater == nil {
		return &RunResult{Code: s.deps.Desktop.Run().Code}, nil
	}
	start := s.deps.Clock.Now()
	checks, cancel := context.WithCancel(ctx)
	staged := make(chan bool, 1)
	go func() {
		staged <- s.check(checks, start)
	}()
	ended := s.deps.Desktop.Run()
	cancel()
	if update.Install(ended, <-staged) {
		if err := updater.Install(ctx); err != nil {
			updater.Discard()
		}
	} else {
		updater.Discard()
	}
	return &RunResult{Code: ended.Code}, nil
}

func (s *Service) check(ctx context.Context, start time.Time) bool {
	updater := s.deps.Updater
	if !update.Possible(updater.Place()) {
		return false
	}
	offered := func(candidate update.Release) bool {
		return update.Newer(candidate, s.deps.Installed)
	}
	next := start.Add(time.Minute)
	for {
		if s.deps.Wait(ctx, next.Sub(s.deps.Clock.Now())) != nil || ctx.Err() != nil {
			return false
		}
		next = s.deps.Clock.Now().Add(24 * time.Hour)
		staged, err := updater.Check(ctx, offered)
		if err == nil && staged && ctx.Err() == nil {
			return true
		}
	}
}
