package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// parent owns one original diagnostic lifetime from before parent admission
// through terminal Save. An unknown admission or outcome fences every later
// diagnostic start in this lifetime. It grants no workspace authority. Its
// own Gate guards every field; L is taken before it, never after.
type parent struct {
	gate                    Gate
	active, blocked, closed bool
	done                    chan struct{}
	cancel                  context.CancelFunc
	operation               string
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

// disposition is read with L held, to coordinate with a recovery reservation.
func (g *parent) disposition() string {
	g.gate.Lock()
	defer g.gate.Unlock()
	if g.blocked {
		return "operation_unknown"
	}
	if g.active {
		return "pending_operation"
	}
	return "settled"
}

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

// original is the original parent's operation ID, empty for none.
func (g *parent) original() string {
	g.gate.Lock()
	defer g.gate.Unlock()
	return g.operation
}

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

// FinishMarkerCommand publishes a live marker permit with Publish.
type FinishMarkerCommand struct{ Publish func() }

// FinishMarkerResult reports the permit published and the parent ended.
type FinishMarkerResult struct{ Published bool }

// FinishMarker publishes a live marker permit only while it ends the
// original parent. The cancellation and closed checks and the publication
// are serialized with StopParent and FreezeParent.
func (v *Service) FinishMarker(ctx context.Context, cmd FinishMarkerCommand) (*FinishMarkerResult, error) {
	if ctx == nil || cmd.Publish == nil {
		return &FinishMarkerResult{}, nil
	}
	g := v.s.parent
	g.gate.Lock()
	defer g.gate.Unlock()
	if !g.active || g.closed || ctx.Err() != nil {
		return &FinishMarkerResult{}, nil
	}
	done := g.done
	g.active, g.cancel = false, nil
	cmd.Publish()
	close(done)
	return &FinishMarkerResult{Published: true}, nil
}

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

// FreezeParentCommand closes parent admission before retirement.
type FreezeParentCommand struct{}

// FreezeParentResult reports a parent still live or unconfirmed.
type FreezeParentResult struct{ Busy bool }

// FreezeParent closes parent admission before retirement judges the ledger,
// and reports a parent still live or unconfirmed, which cannot retire clean.
func (v *Service) FreezeParent(_ context.Context, _ FreezeParentCommand) (*FreezeParentResult, error) {
	g := v.s.parent
	g.gate.Lock()
	defer g.gate.Unlock()
	g.closed = true
	return &FreezeParentResult{Busy: g.active || g.blocked}, nil
}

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

// JoinCollectorsCommand joins the original parent's fixed children.
type JoinCollectorsCommand struct{}

// JoinCollectorsResult is empty: every named child's collection ended.
type JoinCollectorsResult struct{}

// JoinCollectors joins the collections of the original parent's fixed
// children before the journal closes: the parent may return unknown after
// cancellation while a child's collector still finishes. It never starts or
// cancels again. The children are those Collectors names for the original
// parent; it joins nothing when it names none.
func (v *Service) JoinCollectors(_ context.Context, _ JoinCollectorsCommand) (*JoinCollectorsResult, error) {
	children := v.collectors(v.s.parent.original())
	if len(children) == 0 {
		return &JoinCollectorsResult{}, nil
	}
	var pending []<-chan struct{}
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		for _, operation := range children {
			if e := h.Entry(operation); !e.Missing && e.Process != nil && e.Process.Collection != nil {
				pending = append(pending, e.Process.Collection)
			}
		}
	})
	for _, done := range pending {
		<-done
	}
	return &JoinCollectorsResult{}, nil
}
