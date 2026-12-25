package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// FinishCommand says how the page of the granted Send ended. Page is nil where
// the saved conversation may not be changed any more.
type FinishCommand struct {
	ID         string
	State      operation.State
	Code       string
	Deltas     int64
	Characters int64
	Page       *client.Shown
}

// FinishResult has what became of each of the three: the copies, the saved
// conversation and the ledger's result. One that was not kept does not stop the
// next, and its error says by its kind whether it may have been written.
type FinishResult struct {
	Removed   bool
	Saved     *client.Known
	SavedErr  error
	Record    operation.Record
	RecordErr error
}

// Finish removes the copies, keeps the conversation and then the result, once.
// Only the task whose Send was granted is finished: for another nothing is done.
// A run that is lost between the steps leaves the intent, which the next start
// takes for an unknown outcome.
func (s *Service) Finish(ctx context.Context, cmd FinishCommand) (*FinishResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	held := s.held
	if held == nil || held.ID != cmd.ID || !held.Sent {
		return nil, ErrUnavailable
	}
	s.held = nil
	result := &FinishResult{Removed: s.removed(ctx, cmd.ID)}
	ended := operation.Result{State: cmd.State, Code: cmd.Code, Deltas: cmd.Deltas, Characters: cmd.Characters,
		Attachments: int64(len(held.Files)), Cleanup: operation.PendingCleanup}
	for _, file := range held.Files {
		ended.Bytes += file.Bytes
	}
	if result.Removed {
		ended.Cleanup = operation.Removed
	}
	if cmd.Page != nil {
		known, err := s.parts.Saved.Retain(ctx, cmd.ID, conversation.Outcome(cmd.State), *cmd.Page)
		if result.SavedErr = err; err == nil {
			result.Saved = &known
		}
	}
	result.Record, result.RecordErr = s.parts.Ledger.Retain(ctx, cmd.ID, ended)
	return result, nil
}
