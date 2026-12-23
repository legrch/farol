package route

import "context"

type DrainCommand struct{}

// DrainResult: Owing says that a write to the task registry is still to come,
// owed, waiting in its line or behind a Stop that is out.
type DrainResult struct{ Owing bool }

// Drain refuses new holds, turns, grants, calls and summaries from here on.
// Turns that run can still report, answer an issued call and settle.
func (s *Service) Drain(context.Context, DrainCommand) (*DrainResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.route = s.route.Drain()
	return &DrainResult{Owing: len(s.debts) > 0 || len(s.writes) > 0 || len(s.stops) > 0}, nil
}

type CloseCommand struct{}

// CloseResult: Confirmed says that every ending has been told and no goroutine
// of the Service is left. Without it something still waits for a port that has
// not answered; the Service stays closed, and Close can be asked again. A call
// that was still in the Service may leave one more goroutine, which the next
// Close waits for.
type CloseResult struct{ Confirmed bool }

// Close drains, ends every open host side, ends the page attempts, disarms every
// alarm and sends once what the threads owe the task registry, and returns once
// that is done or its context has ended. What is still owed then is not sent
// again, unless its thread writes again before the process ends. A write
// to the task registry that is out or waiting its turn is neither cancelled nor
// overtaken. Close is safe to repeat and to call at once.
//
// Pages are not stopped and can still settle. Close cannot promise that no click
// follows: a grant given before it may still be used, so such a turn keeps its
// record and leaves its task unknown when it settles. Close writes nothing to
// the registry for it; one that never settles leaves the task running, which a
// later start restores as unknown.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	s.parts.Gate.Lock()
	first := s.closed == nil
	var ended []hostEnding
	var owing []func()
	if first {
		s.closed = make(chan struct{})
		next, endings := s.route.Close()
		s.route = next
		// Only an open host side has an alarm, so the endings carry all of them.
		ended = s.ended(endings)
		owing = s.last()
	}
	closed := s.closed
	s.parts.Gate.Unlock()

	if first {
		s.end()
		// Each thread on its own: one that does not return holds no other.
		for _, attempt := range owing {
			go attempt()
		}
		// What is left waits for ports, which may take longer than this caller.
		go s.shut(context.WithoutCancel(ctx), ended, closed)
	}
	if !until(ctx, closed) {
		return &CloseResult{}, nil
	}
	s.parts.Gate.Lock()
	if s.running > 0 && s.quiet == nil {
		s.quiet = make(chan struct{})
	}
	quiet := s.quiet
	s.parts.Gate.Unlock()
	return &CloseResult{Confirmed: quiet == nil || until(ctx, quiet)}, nil
}

// until waits for done, or says that ctx ended first.
func until(ctx context.Context, done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-ctx.Done():
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
}

// shut tells the endings.
func (s *Service) shut(ctx context.Context, ended []hostEnding, closed chan struct{}) {
	s.tell(ctx, ended, true)
	close(closed)
}
