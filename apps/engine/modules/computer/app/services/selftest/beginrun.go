package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// BeginRunCommand opens the fence of one run over its own operation ID and
// workspace.
type BeginRunCommand struct {
	OperationID, Workspace string
}

// BeginRunResult is the admitted run.
type BeginRunResult struct{ Run *Run }

// BeginRun opens a run when staging is configured and live, nothing else of
// the self-test is held, the ledger admits and every record is eligible for
// staging beside. The run ends with ctx or the stage lifetime; it abandons
// itself then if it admitted nothing.
func (v *Service) BeginRun(ctx context.Context, cmd BeginRunCommand) (*BeginRunResult, error) {
	if ctx == nil || ctx.Err() != nil || !mutation.ScratchLeaf(mutation.ScratchPath(cmd.OperationID)) || !mutation.Identifier(cmd.Workspace, 120) {
		return nil, ErrUnavailable
	}
	s := v.s
	var run *Run
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if !s.staging() || !h.Entry(cmd.OperationID).Missing || s.run != nil || s.preflight != nil || s.stagePending || s.closed(h.State()) || ctx.Err() != nil {
			return
		}
		if !priorsEligible(h, "") {
			return
		}
		bounded, cancel := context.WithCancel(ctx)
		stop := v.after(s.lifetime, cancel)
		run = &Run{state: s, service: v, operation: cmd.OperationID, workspace: cmd.Workspace, ctx: bounded, cancel: cancel, stop: stop, released: make(chan struct{})}
		s.run = run
		run.autoStop = v.after(bounded, func() { _, _ = ForRun(v, run).AbandonRun(context.Background(), AbandonRunCommand{}) })
	})
	if run == nil {
		return nil, ErrUnavailable
	}
	return &BeginRunResult{Run: run}, nil
}
