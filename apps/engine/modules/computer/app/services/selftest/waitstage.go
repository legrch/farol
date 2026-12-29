package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// WaitStageCommand joins the held stage and every pending attempt.
type WaitStageCommand struct{}

// WaitStageResult is empty: everything joined has ended.
type WaitStageResult struct{}

// WaitStage joins terminal persistence after the native owner has returned:
// the held stage, the preflight, the run's current call and every pending
// scratch attempt. It never holds L while it waits.
func (v *Service) WaitStage(_ context.Context, _ WaitStageCommand) (*WaitStageResult, error) {
	s := v.s
	var done <-chan struct{}
	var attempts []<-chan struct{}
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if s.stageDone != nil {
			done = s.stageDone
		}
		if s.preflight != nil {
			attempts = append(attempts, s.preflight)
		}
		if s.run != nil && s.run.active && s.run.callDone != nil {
			attempts = append(attempts, s.run.callDone)
		}
		h.Attempts()(func(id string, a *Attempt) bool {
			if h.Entry(id).Phase == ledger.Pending && a.st.done != nil {
				attempts = append(attempts, a.st.done)
			}
			return true
		})
	})
	if done != nil {
		<-done
	}
	for _, attemptDone := range attempts {
		<-attemptDone
	}
	return &WaitStageResult{}, nil
}
