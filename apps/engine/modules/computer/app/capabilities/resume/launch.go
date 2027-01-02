package resume

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Launch resumes the saved connection, once: a second call does nothing. It
// comes last in startup.
func (s *Capability) Launch(ctx context.Context, command capabilityport.ConnectionLaunch) (string, error) {
	s.mu.Lock()
	var turn *run
	if s.launch == nil {
		// Over folders nobody settled there is nothing of an earlier run to give
		// back. What this engine itself stops for a check it still owes.
		if !command.Settled {
			command.PreviousRunClean, command.Successor = false, false
		}
		s.launch = &command
		turn = s.enqueue(func(stops uint64) outcome { return s.look(true, stops) })
	}
	s.mu.Unlock()
	outcome, err := await(ctx, turn)
	if err != nil {
		return "", err
	}
	return string(outcome), nil
}
