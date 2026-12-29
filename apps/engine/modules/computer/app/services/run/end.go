package run

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// EndCommand asks for the orderly end.
type EndCommand struct{}

// EndResult is an orderly end: the close was confirmed and the engine left by
// itself with success.
type EndResult struct{}

// End ends the engine as the desktop's Quit ends one: the stop of the connector,
// where one was asked for, the closing flush of the operations log, the close of
// the session, the end of the input and the exit. Each is sent once. An engine
// that had already left is reported as such.
func (s *Session) End(ctx context.Context, _ EndCommand) (*EndResult, error) {
	select {
	case <-s.engine.Exited():
		s.engine.CloseInput()
		return nil, failure.New(failure.Unknown, codeEnded)
	default:
	}
	stopped := s.disconnect(ctx)
	// A flush that fails holds nothing back, as in the desktop.
	_ = s.within(ctx, flushLimit, s.engine.Flush)
	drained := s.within(ctx, drainLimit, s.engine.Drain)
	if left := s.leave(); stopped != nil || drained != nil || left != clean {
		return nil, failure.New(failure.Unknown, CodeUnconfirmed)
	}
	return &EndResult{}, nil
}

// disconnect says that the host quits, which ends a start still under way, and
// stops the connector. A client that is not confirmed gone may still serve.
func (s *Session) disconnect(ctx context.Context) error {
	if s.facts == nil {
		return nil
	}
	quitting := *s.facts
	quitting.Quitting = true
	// The stop ends the start too, so its answer alone decides.
	_ = s.within(ctx, flushLimit, func(ctx context.Context) error { return s.engine.Tell(ctx, quitting) })
	until := s.now().Add(stopLimit)
	return s.within(ctx, stopLimit+answerLimit, func(ctx context.Context) error { return s.engine.Disconnect(ctx, until) })
}

// within makes one request under its own limit.
func (s *Session) within(ctx context.Context, limit time.Duration, request func(context.Context) error) error {
	bounded, cancel := context.WithCancel(ctx)
	defer cancel()
	expired, stop := s.timers.Timer(limit)
	defer stop()
	answered := make(chan error, 1)
	go func() { answered <- request(bounded) }()
	select {
	case err := <-answered:
		return err
	case <-expired:
		cancel()
		return <-answered
	}
}

// departure is how an engine left once its input ended.
type departure int

const (
	// clean: by itself with success.
	clean departure = iota
	// failed: by itself, with another exit code or by a signal.
	failed
	// forced: it was killed at the limit, and may not even be gone.
	forced
)

// leave ends the engine's input and waits for it, and kills it at the limit.
func (s *Session) leave() departure {
	s.engine.CloseInput()
	if s.exited(exitLimit) {
		if exit := s.engine.Exit(); exit.Code != 0 || exit.Signalled {
			return failed
		}
		return clean
	}
	s.engine.Kill()
	s.exited(reapLimit)
	return forced
}

// exited waits for the engine to leave for at most limit.
func (s *Session) exited(limit time.Duration) bool {
	expired, stop := s.timers.Timer(limit)
	defer stop()
	select {
	case <-s.engine.Exited():
		return true
	case <-expired:
		return false
	}
}
