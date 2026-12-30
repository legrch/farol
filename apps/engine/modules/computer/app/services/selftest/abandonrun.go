package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// AbandonRunCommand abandons the bound run.
type AbandonRunCommand struct{}

// AbandonRunResult is empty: the run's fence is released.
type AbandonRunResult struct{}

// AbandonRun releases a run that admitted nothing. It never removes a fixture
// or settles a journal entry: a run that reached admission keeps its fence
// until an actual cleanup owner exists.
func (on BoundRun) AbandonRun(_ context.Context, _ AbandonRunCommand) (*AbandonRunResult, error) {
	v, run := on.service, on.run
	if run == nil || run.state != v.s {
		return nil, ErrUnavailable
	}
	abandoned := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) { abandoned = v.s.abandon(run, h.Entry) })
	if !abandoned {
		return nil, ErrUnavailable
	}
	return &AbandonRunResult{}, nil
}

// abandon releases run when it is current, outside every call, no stage is
// held and its own operation has no record. The caller holds L.
func (s *state) abandon(run *Run, entry func(string) ledger.Entry) bool {
	if s.run != run || run.active || s.stagePending || !entry(run.operation).Missing {
		return false
	}
	s.release(run)
	return true
}
