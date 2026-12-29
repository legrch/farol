package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// BeginParentCommand admits the original parent of OperationID; Cancel is
// the only signal its owner will ever get.
type BeginParentCommand struct {
	OperationID string
	Cancel      context.CancelFunc
}

// BeginParentResult reports the parent admitted.
type BeginParentResult struct{ Admitted bool }

// BeginParent admits the original parent of one diagnostic when the ledger
// and the stage admission are open, and no parent is live, blocked or
// closed.
func (v *Service) BeginParent(_ context.Context, cmd BeginParentCommand) (*BeginParentResult, error) {
	admitted := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		state := h.State()
		if state.Frozen || v.s.stageClosed || state.Draining || state.Reserved || state.Retired != nil {
			return
		}
		admitted = v.s.parent.begin(cmd.OperationID, cmd.Cancel)
	})
	return &BeginParentResult{Admitted: admitted}, nil
}

func (g *parent) begin(operation string, cancel context.CancelFunc) bool {
	if cancel == nil || operation == "" {
		return false
	}
	g.gate.Lock()
	defer g.gate.Unlock()
	if g.active || g.blocked || g.closed {
		return false
	}
	g.active, g.cancel, g.done, g.operation = true, cancel, make(chan struct{}), operation
	return true
}
