package selftest

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

// CloseCustodyCommand closes the custody the current run still keeps.
type CloseCustodyCommand struct{}

// CloseCustodyResult is empty; the error joins the closes' errors.
type CloseCustodyResult struct{}

// CloseCustody runs after stage admission closed and the run was joined. It
// closes only the original descriptors the run still keeps, the file's
// first; it never retries a filesystem effect.
func (v *Service) CloseCustody(_ context.Context, _ CloseCustodyCommand) (*CloseCustodyResult, error) {
	var directory store.ScratchDirectoryCustody
	var file store.ScratchFileCustody
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if run := v.s.run; run != nil {
			directory, file = run.scratchCustody, run.fixtureCustody
			run.scratchCustody, run.fixtureCustody = nil, nil
		}
	})
	var fileErr, directoryErr error
	if file != nil {
		fileErr = file.Close()
	}
	if directory != nil {
		directoryErr = directory.Close()
	}
	return &CloseCustodyResult{}, errors.Join(fileErr, directoryErr)
}

// JoinCustodyCommand joins the stopped work and closes what it kept.
type JoinCustodyCommand struct{}

// JoinCustodyResult is empty; the error joins the closes' errors.
type JoinCustodyResult struct{}

// JoinCustody is what must happen after the stage owner is closed: the stage
// is joined, then the parent, and only then the run's custody is closed.
// Neither join can fail.
func (v *Service) JoinCustody(ctx context.Context, _ JoinCustodyCommand) (*JoinCustodyResult, error) {
	_, _ = v.WaitStage(ctx, WaitStageCommand{})
	_, _ = v.WaitParent(ctx, WaitParentCommand{})
	_, err := v.CloseCustody(ctx, CloseCustodyCommand{})
	return &JoinCustodyResult{}, err
}
