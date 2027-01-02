package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// CreateHandoffCommand carries the caller's own OperationID: a repeat with the same one
// is the same request.
type CreateHandoffCommand struct {
	OperationID      string
	ProjectID        string
	ExpectedRevision string
	Message          string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// CreateHandoffResult names a dispatch only when Codex answered with its turn.
type CreateHandoffResult struct {
	TaskID     string
	DispatchID string
	Accepted   bool
	Receipt    task.Receipt
}

// CreateHandoff starts one worker per OperationID, however often and from however many
// calls or engine runs it is asked. An error other than domain.ErrUnknown or
// capability.ErrHandoffHeld says that this call stored nothing.
func (s *Service) CreateHandoff(ctx context.Context, cmd CreateHandoffCommand) (*CreateHandoffResult, error) {
	return changed(ctx, s, cmd.DeadlineMillis, task.Create, func(ctx context.Context, one call) (*CreateHandoffResult, error) {
		created, err := one.Effects.Create(ctx, capabilityport.CreateParams{
			Party: one.by,
			Creation: capabilityport.HandoffCreation{
				OperationID: cmd.OperationID,
				ProjectID:   cmd.ProjectID,
				Revision:    cmd.ExpectedRevision,
				Message:     cmd.Message,
			},
		})
		if err != nil {
			return nil, err
		}
		taskID, receipt := created.TaskID, created.Receipt
		out := &CreateHandoffResult{
			TaskID:   taskID,
			Accepted: true,
			Receipt:  receipt,
		}
		if receipt.State == task.Known {
			out.DispatchID = cmd.OperationID
		}
		return out, nil
	})
}
