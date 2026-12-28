package update

import (
	"context"
	"errors"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type CloseCommand struct{}
type CloseResult struct{}

// Close stops new work and waits until the rules report the updater drained and
// the timer owner has returned. Every call starts the close, also one whose
// caller already gave up.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	call, done, err := s.start(rules.Command{Kind: rules.Close})
	if err != nil {
		return nil, err
	}
	_, err = s.await(ctx, call, done)
	if err != nil && !errors.Is(err, ErrUnconfirmed) {
		return nil, err
	}
	// Drained: no bounded effect is left and none can be issued again.
	s.gate.Lock()
	watching := s.watching
	s.gate.Unlock()
	if watching != nil {
		select {
		case <-watching:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	return &CloseResult{}, nil
}

// closeBound is how long the engine's close waits for the drain. The channel is
// lost by then, so nothing outside the engine is waited for.
const closeBound = 5 * time.Second

type ShutdownCommand struct{}
type ShutdownResult struct{}

// Shutdown is the updater's step of the engine's close. The desktop is gone or
// about to be, so it ends the channel first, which refuses every further open,
// and then closes the updater within closeBound. An unconfirmed close of an
// abandoned write is an error and never reported as clean.
func (l *Lifetime) Shutdown(ctx context.Context, _ ShutdownCommand) (*ShutdownResult, error) {
	_, _ = l.Lose(ctx, LoseCommand{})
	service, err := l.Opened()
	if err != nil {
		return &ShutdownResult{}, nil
	}
	bounded, end := l.within(ctx, closeBound)
	defer end()
	_, err = service.Close(bounded, CloseCommand{})
	if errors.Is(err, context.Canceled) {
		err = context.Cause(bounded)
	}
	select {
	case <-l.initialized:
	case <-bounded.Done():
		err = errors.Join(err, context.Cause(bounded))
	}
	if err != nil {
		return nil, err
	}
	return &ShutdownResult{}, nil
}

// within is ctx for this long at most. What ended it is its cause.
func (l *Lifetime) within(ctx context.Context, bound time.Duration) (context.Context, func()) {
	bounded, end := context.WithCancelCause(ctx)
	late, release := l.deps.Timers.Timer(bound)
	go func() {
		select {
		case <-late:
			end(context.DeadlineExceeded)
		case <-bounded.Done():
		}
	}()
	return bounded, func() {
		release()
		end(nil)
	}
}
