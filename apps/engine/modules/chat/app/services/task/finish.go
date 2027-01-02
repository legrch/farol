package task

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// FinishTaskCommand says how the page of the granted Send ended. Page is nil where
// the saved conversation may not be changed any more.
type FinishTaskCommand struct {
	ID         string
	State      operation.State
	Code       string
	Deltas     int64
	Characters int64
	Page       *conversation.Shown
}

// FinishTaskResult has what became of each of the three: the copies, the saved
// conversation and the ledger's result. One that was not kept does not stop the
// next, and its error says by its kind whether it may have been written.
type FinishTaskResult struct {
	Removed   bool
	Saved     *conversation.Known
	SavedErr  error
	Record    operation.Record
	RecordErr error
}

// FinishTask keeps what the granted Send leaves, once.
func (s *Service) FinishTask(ctx context.Context, cmd FinishTaskCommand) (*FinishTaskResult, error) {
	got, err := s.parts.Prepared.Finish(ctx, capabilityport.PreparedEnd{
		ID:         cmd.ID,
		State:      cmd.State,
		Code:       cmd.Code,
		Deltas:     cmd.Deltas,
		Characters: cmd.Characters,
		Page:       cmd.Page,
	})
	if err != nil {
		return nil, err
	}
	return &FinishTaskResult{
		Removed:   got.Removed,
		Saved:     got.Saved,
		SavedErr:  got.SavedErr,
		Record:    got.Record,
		RecordErr: got.RecordErr,
	}, nil
}
