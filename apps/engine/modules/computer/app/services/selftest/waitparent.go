package selftest

import "context"

// WaitParentCommand joins the live parent.
type WaitParentCommand struct{}

// WaitParentResult is empty: no parent is live.
type WaitParentResult struct{}

// WaitParent joins the live parent, if any.
func (v *Service) WaitParent(_ context.Context, _ WaitParentCommand) (*WaitParentResult, error) {
	g := v.s.parent
	g.gate.Lock()
	done, active := g.done, g.active
	g.gate.Unlock()
	if active && done != nil {
		<-done
	}
	return &WaitParentResult{}, nil
}
