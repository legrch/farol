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

// release lets go of the original Stop of an earlier run. The lifetime is held
// alone, so no member is left; what remains to prove is its shell commands,
// which is asked before their markers become history.
func (s *Service) release(ctx context.Context, inherited func(context.Context, bool) (bool, error)) (bool, error) {
	if inherited == nil {
		return false, nil
	}
	fenced, err := s.files.Fenced()
	if err != nil {
		return false, err
	}
	return inherited(ctx, domain.Proven(fenced))
}
