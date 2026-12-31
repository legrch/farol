package task

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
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

// Submit judges the task again and then records the intent. A preview that never
// will be sent is given up in the same command. The permit is of the
// moment it was asked: a task that expires while the intent is written is sent.
// An intent that may be stored is never asked for again, and its copies are
// removed.
func (s *Service) Submit(ctx context.Context, cmd SubmitCommand) (*SubmitResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !operation.Identifier(cmd.ID) {
		return nil, ErrUnavailable
	}
	if s.held != nil && s.held.ID() == cmd.ID && s.held.Sent() {
		return nil, errUnconfirmed
	}
	verdict := s.verdict(ctx, operation.Attachment, cmd.ID, cmd.Facts)
	if verdict.Code == "" && !cmd.Saved {
		verdict = task.Refused(task.ErrAttachmentExpired, true)
	}
	if verdict.Code != "" {
		result := &SubmitResult{Verdict: verdict}
		// A read-only task of that ID is not this command's to give up.
		if verdict.Drop && (s.held == nil || s.held.ID() != cmd.ID || s.held.Kind == operation.Attachment) {
			result.Dropped = s.cancel(ctx, CancelCommand{ID: cmd.ID})
		}
		return result, nil
	}
	next, err := s.held.Dispatch(cmd.ID)
	if err != nil {
		return nil, ErrUnavailable
	}
	_, granted, err := s.parts.Ledger.Intent(ctx, cmd.ID)
	var own *failure.Error
	if errors.As(err, &own) && own.Kind() != failure.Unknown {
		// Nothing was written: the preview stands.
		return nil, err
	}
	if err != nil || !granted {
		s.removed(ctx, cmd.ID)
		s.held = nil
		return nil, errUnconfirmed
	}
	s.held = &next
	files := next.Files()
	return &SubmitResult{Granted: true, Message: task.Compose(files), Files: files, Verdict: verdict}, nil
}
