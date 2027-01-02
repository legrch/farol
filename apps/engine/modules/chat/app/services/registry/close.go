package registry

import "context"

type CloseCommand struct{}

// Close ends the service: it gives up the ownership of the stored tasks, once
// the running change and its save have ended, and answers nothing afterwards. A
// second Close does nothing. It removes no task; Remove does.
func (s *Service) Close(context.Context, CloseCommand) error {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	held := s.held
	s.held, s.opened, s.closed = nil, false, true
	if held != nil {
		return held.Close()
	}
	return nil
}
