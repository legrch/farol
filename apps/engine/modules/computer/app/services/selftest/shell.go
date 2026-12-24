package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// BeginShellCommand enters one shell check inside run's fence. Claim binds
// the check to the run, at most once; it runs with L held and must only
// take the check's own lock.
type BeginShellCommand struct {
	Run   *Run
	Claim func() bool
}

// BeginShellResult is the check's call.
type BeginShellResult struct{ *Call }

// BeginShell reserves one shell check inside the original whole-run fence,
// when run is fenced and its own creation is settled with its engine at its
// own scratch path. A process result is not proof that its collector or
// descendants have settled; cleanup checks those owners independently.
func (v *Service) BeginShell(ctx context.Context, cmd BeginShellCommand) (*BeginShellResult, error) {
	s, r := v.s, cmd.Run
	var out *Call
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if cmd.Claim == nil || !s.fenced(h, r) {
			return
		}
		a, e, ok := own(h, r)
		if !ok || a.st.engine == nil || e.Edit.Path != r.scratchPath() || !cmd.Claim() {
			return
		}
		out = v.call(ctx, r, r.enter(), false, nil)
	})
	if out == nil {
		return nil, ErrUnavailable
	}
	return &BeginShellResult{Call: out}, nil
}

// ShellCollectionQuery asks for the collection of OperationID's process.
type ShellCollectionQuery struct{ OperationID string }

// ShellCollectionResult is the original collection, nil when the record has
// no process collector.
type ShellCollectionResult struct{ Done <-chan struct{} }

// ShellCollection is the original collection of a shell check's process.
func (v *Service) ShellCollection(_ context.Context, q ShellCollectionQuery) (*ShellCollectionResult, error) {
	var done <-chan struct{}
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if e := h.Entry(q.OperationID); !e.Missing && e.Process != nil {
			done = e.Process.Collection
		}
	})
	return &ShellCollectionResult{Done: done}, nil
}

// ShellSettledQuery asks whether OperationID's process settled.
type ShellSettledQuery struct{ OperationID string }

// ShellSettledResult reports the process settled.
type ShellSettledResult struct{ Settled bool }

// ShellSettled reports a shell check's process settled with its collection,
// cancellation and publication all certain.
func (v *Service) ShellSettled(_ context.Context, q ShellSettledQuery) (*ShellSettledResult, error) {
	settled := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) { settled = ledger.ProcessSettled(h.Entry(q.OperationID)) })
	return &ShellSettledResult{Settled: settled}, nil
}
