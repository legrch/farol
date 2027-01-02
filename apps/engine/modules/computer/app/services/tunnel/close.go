package tunnel

import "context"

// CloseCommand ends the tunnel.
type CloseCommand struct{}

// Close ends the tunnel and joins the jobs. A second one asks the owner again and
// answers what the owner says. No context ends it: an end once begun is finished.
func (s *Service) Close(context.Context, CloseCommand) error {
	err := s.deps.Tunnel.Shutdown(s.cancel)
	s.join()
	return err
}

// join waits until no job is left. The owner is shut, so none begins.
func (s *Service) join() {
	s.mutex.Lock()
	if s.jobs == 0 {
		s.mutex.Unlock()
		return
	}
	if s.idle == nil {
		s.idle = make(chan struct{})
	}
	idle := s.idle
	s.mutex.Unlock()
	<-idle
}
