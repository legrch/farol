package task

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/modules/chat/domain/task"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// SubmitCommand asks for the one Send of the held attachment task, under the
// facts of now.
type SubmitCommand struct {
	ID    string
	Facts task.Facts
}

// SubmitResult permits the Send only where Granted; otherwise Verdict says why
// not and nothing was written.
type SubmitResult struct {
	Granted bool
	Verdict task.Verdict
}

// Submit judges the task again and then records the intent. The permit is of the
// moment it was asked: a task that expires while the intent is written is sent.
// An intent that may be stored is never asked for again, and its copies are
// removed.
func (s *Service) Submit(ctx context.Context, cmd SubmitCommand) (*SubmitResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if s.held != nil && s.held.ID == cmd.ID && s.held.Sent {
		return nil, ErrUnconfirmed
	}
	verdict := s.verdict(ctx, operation.Attachment, cmd.ID, cmd.Facts)
	if verdict.Code != "" {
		return &SubmitResult{Verdict: verdict}, nil
	}
	granted, err := s.parts.Ledger.Intent(ctx, cmd.ID)
	var own *failure.Error
	if errors.As(err, &own) && own.Kind() != failure.Unknown {
		// Nothing was written: the preview stands.
		return nil, err
	}
	if err != nil || !granted {
		s.removed(ctx, cmd.ID)
		s.held = nil
		return nil, ErrUnconfirmed
	}
	s.held.Sent = true
	return &SubmitResult{Granted: true, Verdict: verdict}, nil
}
