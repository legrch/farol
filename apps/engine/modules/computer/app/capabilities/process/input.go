package process

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Input answers the child's input while the original execution is still
// authorized and the command still takes input. A new approval can grant reads
// of a past result, never extend the original execution.
func (s *live) Input(ctx context.Context, handle string) (clientport.ChildInput, error) {
	if err := s.current(ctx); err != nil {
		return nil, err
	}
	s.gate.Lock()
	child, ok := s.child.(clientport.ChildInput)
	ready := ok && s.started && s.handle == handle && !s.cancelAttempted && !s.uncertain && !s.completed && !s.terminal
	s.gate.Unlock()
	if !ready {
		return nil, fail("PROCESS_UNAVAILABLE", false)
	}
	return child, nil
}
