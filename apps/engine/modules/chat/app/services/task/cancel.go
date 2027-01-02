package task

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"

	"context"
)

// CancelCommand gives a task up: before its Send, after it, or one that is no
// longer held. KeepRecord leaves the ledger's record to the next start, for a
// Quit and for a preparation whose answer was lost.
type CancelCommand struct {
	ID         string
	KeepRecord bool
}

// CancelResult says whether the private copies are gone, or will be as soon as
// their copy ends. Discard is why the record was not discarded: it is said beside
// the removal, which it does not undo.
type CancelResult struct {
	Removed bool
	Discard error
}

// Cancel gives a task up.
func (s *Service) Cancel(ctx context.Context, cmd CancelCommand) (*CancelResult, error) {
	got, err := s.parts.Prepared.Cancel(ctx, capabilityport.CancelParams{
		ID:         cmd.ID,
		KeepRecord: cmd.KeepRecord,
	})
	if err != nil {
		return nil, err
	}
	return &CancelResult{
		Removed: got.Removed,
		Discard: got.Discard,
	}, nil
}
