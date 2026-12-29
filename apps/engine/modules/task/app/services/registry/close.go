package registry

import "context"

type CloseCommand struct{}

type CloseResult struct{}

// Close ends the service: it gives up the ownership of the stored tasks, once
// the running change and its save have ended, and answers nothing afterwards. A
// second Close does nothing. It removes no task; Remove does.
func (s *Service) Close(context.Context, CloseCommand) (*CloseResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.stop()
	held := s.held
	s.held, s.opened, s.closed = nil, false, true
	if held != nil {
		if err := held.Close(); err != nil {
			return nil, err
		}
	}
	return &CloseResult{}, nil
}
