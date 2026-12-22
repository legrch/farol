package route

import "context"

type DrainCommand struct{}

type DrainResult struct{}

// Drain refuses new holds, turns, grants, calls and summaries from here on.
// Turns that run can still report, answer an issued call and settle.
func (s *Service) Drain(context.Context, DrainCommand) (*DrainResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.route = s.route.Drain()
	return &DrainResult{}, nil
}

type CloseCommand struct{}

// CloseResult: Confirmed says that every ending has been told and no goroutine
// of the Service is left. Without it something still waits for a port that has
// not answered; the Service stays closed, and Close can be asked again.
type CloseResult struct{ Confirmed bool }

// Close drains, ends every open host side, ends the page attempts and disarms
// every alarm, and returns once that is done or its context has ended. A write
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
	if first {
		s.closed = make(chan struct{})
		next, endings := s.route.Close()
		s.route = next
		// Only an open host side has an alarm, so the endings carry all of them.
		ended = s.ended(endings)
	}
	closed := s.closed
	s.parts.Gate.Unlock()

	if first {
		s.end()
		// What is left waits for ports, which may take longer than this caller.
		go s.shut(context.WithoutCancel(ctx), ended, closed)
	}
	select {
	case <-closed:
	case <-ctx.Done():
		select {
		case <-closed:
		default:
			return &CloseResult{}, nil
		}
	}
	return &CloseResult{Confirmed: true}, nil
}

// shut tells the endings and waits for what still runs.
func (s *Service) shut(ctx context.Context, ended []hostEnding, closed chan struct{}) {
	s.tell(ctx, ended, true)

	s.parts.Gate.Lock()
	var quiet chan struct{}
	if s.running > 0 {
		quiet = make(chan struct{})
		s.quiet = quiet
	}
	s.parts.Gate.Unlock()
	if quiet != nil {
		<-quiet
	}
	close(closed)
}
