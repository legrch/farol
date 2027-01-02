package task

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// CancelTaskCommand gives a task up: before its Send, after it, or one that is no
// longer held. KeepRecord leaves the ledger's record to the next start, for a
// Quit and for a preparation whose answer was lost.
type CancelTaskCommand struct {
	ID         string
	KeepRecord bool
}

// CancelTaskResult says whether the private copies are gone, or will be as soon as
// their copy ends. Discard is why the record was not discarded: it is said beside
// the removal, which it does not undo.
type CancelTaskResult struct {
	Removed bool
	Discard error
}

// CancelTask gives a task up.
func (s *Service) CancelTask(ctx context.Context, cmd CancelTaskCommand) (*CancelTaskResult, error) {
	got, err := s.parts.Prepared.Cancel(ctx, capabilityport.CancelParams{
		ID:         cmd.ID,
		KeepRecord: cmd.KeepRecord,
	})
	if err != nil {
		return nil, err
	}
	return &CancelTaskResult{
		Removed: got.Removed,
		Discard: got.Discard,
	}, nil
}
