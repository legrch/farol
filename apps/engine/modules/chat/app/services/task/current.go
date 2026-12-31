package task

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// CurrentQuery is the desktop's one question: may a preview of this kind be
// made, and what is the held one worth. ID is that of the preview of this kind
// on screen and Shown that of the one of either kind, empty when there is none.
type CurrentQuery struct {
	Kind      operation.Kind
	Workspace string
	ID        string
	Shown     string
	Facts     task.Facts
}

// CurrentResult has both answers. Refusal is empty when a preview may be made;
// Verdict is that of the preview named.
type CurrentResult struct {
	Refusal string
	Verdict task.Verdict
}

// Current writes nothing.
func (s *Service) Current(ctx context.Context, query CurrentQuery) (*CurrentResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	result := &CurrentResult{}
	if refusal := s.admit(query.Kind, query.Workspace, query.Shown, query.Facts); refusal != nil {
		var own *failure.Error
		if !errors.As(refusal, &own) {
			return nil, refusal
		}
		result.Refusal = own.Code()
	}
	if query.ID != "" {
		result.Verdict = s.verdict(ctx, query.Kind, query.ID, query.Facts)
	}
	return result, nil
}
