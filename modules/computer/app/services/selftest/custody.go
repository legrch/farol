package selftest

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/port"
)

// CloseCustodyCommand closes the custody the current run still keeps.
type CloseCustodyCommand struct{}

// CloseCustodyResult is empty; the error joins the closes' errors.
type CloseCustodyResult struct{}

// CloseCustody runs after stage admission closed and the run was joined. It
// closes only the original descriptors the run still keeps, the file's
// first; it never retries a filesystem effect.
func (v *Service) CloseCustody(_ context.Context, _ CloseCustodyCommand) (*CloseCustodyResult, error) {
	var directory port.ScratchDirectoryCustody
	var file port.ScratchFileCustody
	v.ledger.With(func(port.LedgerHeld[*Attempt]) {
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
