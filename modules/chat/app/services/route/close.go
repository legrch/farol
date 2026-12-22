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

type CloseResult struct{}

// Close drains, ends every open host side, ends the page attempts and disarms
// every alarm. It returns once the Service has no goroutine left, however often
// and at once it is called. Pages are not stopped and can still settle.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	s.parts.Gate.Lock()
	if closed := s.closed; closed != nil {
		s.parts.Gate.Unlock()
		<-closed
		return &CloseResult{}, nil
	}
	closed := make(chan struct{})
	s.closed = closed
	next, endings := s.route.Close()
	s.route = next
	// Only an open host side has an alarm, so the endings carry all of them.
	ended := s.ended(endings)
	s.parts.Gate.Unlock()

	s.end()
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
	return &CloseResult{}, nil
}
