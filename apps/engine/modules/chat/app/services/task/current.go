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

// standing is the held task that a new preview may not take the place of: one
// that the desktop still shows within its time, or one whose Send was granted.
// The time is that of a preview: a page may run longer, and how it ended is kept
// only while its task is held. The gate is held.
func (s *Service) standing(shown string) *task.Task {
	held := s.held
	if held == nil || held.Sent() {
		return held
	}
	if held.ID() != shown || held.Expired(s.parts.Clock.Now()) {
		return nil
	}
	return held
}

// admit is why no preview of this kind may be made now. The gate is held.
func (s *Service) admit(kind operation.Kind, workspace, shown string, facts task.Facts) error {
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
	if held := s.standing(shown); held != nil && held.Kind != kind {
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
	if s.held == nil || s.held.ID() != id || s.held.Kind != kind {
		if kind == operation.Attachment {
			return task.Refused(task.ErrAttachmentAbsent, true)
		}
		return task.Refused(task.ErrReadAbsent, true)
	}
	verdict := s.held.Current(facts, s.parts.Clock.Now())
	if verdict.Code != "" || kind != operation.Attachment {
		return verdict
	}
	if err := s.parts.Files.Verify(ctx, s.held.Files()); err != nil {
		why := task.ErrStaging
		var own *failure.Error
		if errors.As(err, &own) {
			why = own
		}
		verdict.Code, verdict.Drop = why.Code(), true
	}
	return verdict
}
