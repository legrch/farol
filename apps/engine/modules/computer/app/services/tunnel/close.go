package tunnel

import "context"

// CloseCommand ends the tunnel.
type CloseCommand struct{}

// CloseResult says that the tunnel ended and no job is left.
type CloseResult struct{}

// Close ends the tunnel and joins the jobs. A second one asks the owner again and
// answers what the owner says. No context ends it: an end once begun is finished.
func (s *Service) Close(context.Context, CloseCommand) (*CloseResult, error) {
	s.mutex.lock()
	s.shut = true
	s.stops++
	owner := s.owner
	s.mutex.unlock()
	s.cancel()
	var err error
	if owner != nil {
		err = owner.Shutdown()
	}
	s.join()
	if err != nil {
		return nil, err
	}
	return &CloseResult{}, nil
}

// join waits until no job is left. The service is shut, so none begins.
func (s *Service) join() {
	s.mutex.lock()
	if s.jobs == 0 {
		s.mutex.unlock()
		return
	}
	if s.idle == nil {
		s.idle = make(chan struct{})
	}
	idle := s.idle
	s.mutex.unlock()
	<-idle
}
