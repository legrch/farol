package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// BeginStop closes admission: no process joins from here on. It answers the
// revision of this Stop. It waits for no lock, so it wins over a preparation that is waiting for one.
func (s *Capability) BeginStop(context.Context) (connector.StartRevision, error) {
	revision := connector.StartRevision{Lifetime: s.id}
	s.with(func(state *domain.State) {
		state.Stop()
		revision.Stop = state.Stops()
	})
	if err := s.files.Ensure(); err != nil {
		return connector.StartRevision{}, domain.Refused(err)
	}
	if _, err := s.files.Mark(domain.Stopping); err != nil {
		return connector.StartRevision{}, domain.Refused(err)
	}
	s.turn <- struct{}{}
	close(s.stopped)
	s.stopped = make(chan struct{})
	<-s.turn
	return revision, nil
}
