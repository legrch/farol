package connection

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// CalledOffCommand says that the update of that drain was called off and that
// its admissions were given back.
type CalledOffCommand struct{ Drain string }

// CalledOffResult is what became of the connection.
type CalledOffResult struct {
	Outcome
	Run string
}

// CalledOff gives the connection back for exactly that drain, once. A drain this
// process does not know gives back nothing: the next launch looks at what is
// saved. It is refused, and the drain not spent, while the desktop is closed: its
// word that it is open again may not have arrived yet.
func (s *Service) CalledOff(ctx context.Context, command CalledOffCommand) (*CalledOffResult, error) {
	if s.deps.Desktop.Closed() {
		return &CalledOffResult{Outcome: refused(connector.RefusedAuthority)}, nil
	}
	s.mu.lock()
	taken := s.drain
	if command.Drain == "" || command.Drain != s.drained {
		taken = nil
	}
	if taken != nil {
		s.drain, s.drained = nil, ""
	}
	s.mu.unlock()
	if taken == nil {
		return &CalledOffResult{Outcome: Outcome{Status: Done}, Run: runSkipped}, nil
	}
	run, err := s.deps.Resume.CalledOff(ctx, *taken)
	if err != nil {
		return nil, err
	}
	s.takeWaited()
	s.move()
	return &CalledOffResult{Outcome: ran(run), Run: run}, nil
}
