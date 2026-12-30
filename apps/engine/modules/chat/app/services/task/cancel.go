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

// cancel gives up the task of one valid operation ID. The gate is held.
func (s *Service) cancel(ctx context.Context, cmd CancelCommand) *CancelResult {
	// A copy under way cannot be deleted from under its own writing: nothing of
	// it is held or recorded, and its files go when it ends.
	if s.pending != nil && s.pending.id == cmd.ID {
		s.pending.abandoned = true
		return &CancelResult{Removed: true}
	}
	if s.held == nil || s.held.ID() != cmd.ID {
		return &CancelResult{Removed: s.removed(ctx, cmd.ID)}
	}
	removed, err := s.forget(ctx, cmd.KeepRecord)
	return &CancelResult{Removed: removed, Discard: err}
}

// forget ends the held task, if there is one. It is gone also where its record
// could not be discarded: the next start does that. The gate is held.
func (s *Service) forget(ctx context.Context, keepRecord bool) (removed bool, err error) {
	held := s.held
	if held == nil {
		return true, nil
	}
	s.held = nil
	if held.Kind != operation.Attachment {
		return true, nil
	}
	removed = s.removed(ctx, held.ID())
	if keepRecord || held.Sent() {
		return removed, nil
	}
	return removed, s.parts.Ledger.Discard(ctx, held.ID())
}
