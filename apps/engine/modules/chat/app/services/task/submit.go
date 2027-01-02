package task

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// SubmitTaskCommand asks for the one Send of the held attachment task, under the
// facts of now. Saved: the saved conversation is still the one the preview was
// made beside.
type SubmitTaskCommand struct {
	ID    string
	Facts task.Facts
	Saved bool
}

// SubmitTaskResult permits the Send only where Granted, of the Message with the
// Files; otherwise Verdict says why not and no intent was written. Dropped is
// what became of a preview whose verdict gives it up.
type SubmitTaskResult struct {
	Granted bool
	Message string
	Files   []task.File
	Verdict task.Verdict
	Dropped *CancelTaskResult
}

// SubmitTask asks for the one Send of the held attachment task.
func (s *Service) SubmitTask(ctx context.Context, cmd SubmitTaskCommand) (*SubmitTaskResult, error) {
	got, err := s.parts.Prepared.Submit(ctx, capabilityport.SubmitParams{
		ID:    cmd.ID,
		Facts: cmd.Facts,
		Saved: cmd.Saved,
	})
	if err != nil {
		return nil, err
	}
	result := &SubmitTaskResult{
		Granted: got.Granted,
		Message: got.Message,
		Files:   got.Files,
		Verdict: got.Verdict,
	}
	if got.Dropped != nil {
		result.Dropped = &CancelTaskResult{
			Removed: got.Dropped.Removed,
			Discard: got.Dropped.Discard,
		}
	}
	return result, nil
}
