package registry

import "context"

// CloseRegistry ends the service: it gives up the ownership of the stored tasks, once
// the running change and its save have ended, and answers nothing afterwards. A
// second Close does nothing. It removes no task; Remove does.
func (s *Service) CloseRegistry(context.Context) error {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	held := s.held
	s.held, s.opened, s.closed = nil, false, true
	if held != nil {
		return held.Close()
	}
	return nil
}
