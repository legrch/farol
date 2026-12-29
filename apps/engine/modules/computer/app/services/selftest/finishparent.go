package selftest

import "context"

// FinishParentCommand ends the live parent; Uncertain blocks every later one.
type FinishParentCommand struct{ Uncertain bool }

// FinishParentResult is empty: the live parent, if any, ended.
type FinishParentResult struct{}

// FinishParent ends the live parent; an uncertain end blocks every later one.
func (v *Service) FinishParent(_ context.Context, cmd FinishParentCommand) (*FinishParentResult, error) {
	g := v.s.parent
	g.gate.Lock()
	defer g.gate.Unlock()
	if !g.active {
		return &FinishParentResult{}, nil
	}
	if cmd.Uncertain {
		g.blocked = true
	}
	g.active, g.cancel = false, nil
	close(g.done)
	return &FinishParentResult{}, nil
}
