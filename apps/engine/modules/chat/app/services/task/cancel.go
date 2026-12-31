package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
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

// Cancel removes the copies and, of a preview that was never sent, discards the
// record. Neither a record nor a copy that stayed fails the call.
func (s *Service) Cancel(ctx context.Context, cmd CancelCommand) (*CancelResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !operation.Identifier(cmd.ID) {
		return nil, ErrUnavailable
	}
	return s.cancel(ctx, cmd), nil
}
