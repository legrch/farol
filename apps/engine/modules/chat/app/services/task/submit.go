package task

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// SubmitCommand asks for the one Send of the held attachment task, under the
// facts of now. Saved: the saved conversation is still the one the preview was
// made beside.
type SubmitCommand struct {
	ID    string
	Facts task.Facts
	Saved bool
}

// SubmitResult permits the Send only where Granted, of the Message with the
// Files; otherwise Verdict says why not and no intent was written. Dropped is
// what became of a preview whose verdict gives it up.
type SubmitResult struct {
	Granted bool
	Message string
	Files   []task.File
	Verdict task.Verdict
	Dropped *CancelResult
}

// Submit asks for the one Send of the held attachment task.
func (s *Service) Submit(ctx context.Context, cmd SubmitCommand) (*SubmitResult, error) {
	got, err := s.parts.Prepared.Submit(ctx, capabilityport.SubmitParams{
		ID:    cmd.ID,
		Facts: cmd.Facts,
		Saved: cmd.Saved,
	})
	if err != nil {
		return nil, err
	}
	result := &SubmitResult{
		Granted: got.Granted,
		Message: got.Message,
		Files:   got.Files,
		Verdict: got.Verdict,
	}
	if got.Dropped != nil {
		result.Dropped = &CancelResult{
			Removed: got.Dropped.Removed,
			Discard: got.Dropped.Discard,
		}
	}
	return result, nil
}
