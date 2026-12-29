package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// CloseStageAdmissionCommand closes stage admission for good.
type CloseStageAdmissionCommand struct{}

// CloseStageAdmissionResult is empty: admission is closed.
type CloseStageAdmissionResult struct{}

// CloseStageAdmission must precede the stage owner's join. Under the same L
// it makes a later Reserve impossible before WaitStage reads the held
// stage, and it cancels the current run.
func (v *Service) CloseStageAdmission(_ context.Context, _ CloseStageAdmissionCommand) (*CloseStageAdmissionResult, error) {
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		v.s.stageClosed = true
		if v.s.run != nil {
			v.s.run.cancel()
		}
	})
	return &CloseStageAdmissionResult{}, nil
}
