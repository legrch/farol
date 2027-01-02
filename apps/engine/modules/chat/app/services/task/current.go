package task

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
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
func (s *Service) Current(ctx context.Context, q CurrentQuery) (*CurrentResult, error) {
	currentResult, err := s.parts.Prepared.Current(ctx, capabilityport.CurrentParams{
		Kind:      q.Kind,
		Workspace: q.Workspace,
		ID:        q.ID,
		Shown:     q.Shown,
		Facts:     q.Facts,
	})
	if err != nil {
		return nil, err
	}
	refusal, verdict := currentResult.Refusal, currentResult.Verdict
	return &CurrentResult{
		Refusal: refusal,
		Verdict: verdict,
	}, nil
}
