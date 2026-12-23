package task

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/modules/chat/domain/task"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// CurrentQuery is the desktop's one question: may a preview of this kind be
// made, and what is the held one worth. ID is that of the preview on screen,
// empty when there is none.
type CurrentQuery struct {
	Kind      operation.Kind
	Workspace string
	ID        string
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
	if refusal := s.admit(query.Kind, query.Workspace, query.Facts); refusal != nil {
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

// admit is why no preview of this kind may be made now. The gate is held.
func (s *Service) admit(kind operation.Kind, workspace string, facts task.Facts) error {
	attachment := kind == operation.Attachment
	// While files are being copied no other preview is made.
	if s.preparing() {
		if attachment {
			return task.ErrAttachmentPending
		}
		return task.ErrReadPending
	}
	// A copy that is still out after its preparation was answered takes in no
	// other one.
	if attachment && (s.broken || s.pending != nil) {
		return task.ErrStaging
	}
	if s.held != nil && s.held.Kind != kind && !s.held.Expired(s.parts.Clock.Now()) {
		if attachment {
			return task.ErrAttachmentPending
		}
		return task.ErrReadPending
	}
	return task.Admit(kind, workspace, facts)
}

// verdict judges the named task and, of one that may be sent, its copies. The
// gate is held.
func (s *Service) verdict(ctx context.Context, kind operation.Kind, id string, facts task.Facts) task.Verdict {
	if kind == operation.Attachment && s.preparing() && s.pending.id == id {
		return task.Refused(task.ErrAttachmentPending, false)
	}
	if s.held == nil || s.held.ID != id || s.held.Kind != kind {
		if kind == operation.Attachment {
			return task.Refused(task.ErrAttachmentAbsent, true)
		}
		return task.Refused(task.ErrReadAbsent, true)
	}
	verdict := s.held.Current(facts, s.parts.Clock.Now())
	if verdict.Code != "" || kind != operation.Attachment {
		return verdict
	}
	if err := s.parts.Files.Verify(ctx, s.held.Files); err != nil {
		why := task.ErrStaging
		var own *failure.Error
		if errors.As(err, &own) {
			why = own
		}
		verdict.Code, verdict.Drop = why.Code(), true
	}
	return verdict
}
