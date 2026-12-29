package selftest

import "context"

// StopParentCommand closes parent admission.
type StopParentCommand struct{}

// StopParentResult is empty: admission is closed and the parent signalled.
type StopParentResult struct{}

// StopParent closes parent admission and signals only the original attempt;
// it never retries it. WaitParent is separate, so no lock is held during a
// join.
func (v *Service) StopParent(_ context.Context, _ StopParentCommand) (*StopParentResult, error) {
	g := v.s.parent
	g.gate.Lock()
	g.closed = true
	cancel := g.cancel
	g.gate.Unlock()
	if cancel != nil {
		cancel()
	}
	return &StopParentResult{}, nil
}
