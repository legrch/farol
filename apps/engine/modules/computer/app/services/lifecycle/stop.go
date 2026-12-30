package lifecycle

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type StopCommand struct{}

type StopResult struct{ Revision Revision }

// Stop closes admission: no process joins from here on. It waits for no lock,
// so it wins over a preparation that is waiting for one.
func (s *Service) Stop(context.Context, StopCommand) (*StopResult, error) {
	revision := Revision{Lifetime: s.id}
	s.with(func(state *domain.State) {
		state.Stop()
		revision.Stop = state.Stops()
	})
	if err := s.files.Ensure(); err != nil {
		return nil, domain.Refused(err)
	}
	if _, err := s.files.Mark(domain.Stopping); err != nil {
		return nil, domain.Refused(err)
	}
	s.turn <- struct{}{}
	close(s.stopped)
	s.stopped = make(chan struct{})
	<-s.turn
	return &StopResult{Revision: revision}, nil
}
