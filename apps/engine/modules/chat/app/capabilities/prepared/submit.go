package prepared

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Submit judges the task again and then records the intent. A preview that never
// will be sent is given up in the same command. The permit is of the
// moment it was asked: a task that expires while the intent is written is sent.
// An intent that may be stored is never asked for again, and its copies are
// removed.
func (c *Capability) Submit(ctx context.Context, params capabilityport.SubmitParams) (*capabilityport.PreparedSubmission, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !operation.Identifier(params.ID) {
		return nil, ErrUnavailable
	}
	if c.held != nil && c.held.ID() == params.ID && c.held.Sent() {
		return nil, errUnconfirmed
	}
	verdict := c.verdict(ctx, operation.Attachment, params.ID, params.Facts)
	if verdict.Code == "" && !params.Saved {
		verdict = task.Refused(domain.ErrAttachmentExpired, true)
	}
	if verdict.Code != "" {
		result := &capabilityport.PreparedSubmission{Verdict: verdict}
		// A read-only task of that ID is not this command's to give up.
		if verdict.Drop && (c.held == nil || c.held.ID() != params.ID || c.held.Kind() == operation.Attachment) {
			result.Dropped = c.cancel(ctx, params.ID, false)
		}
		return result, nil
	}
	next, err := c.held.Dispatch(params.ID)
	if err != nil {
		return nil, ErrUnavailable
	}
	intentResult, err := c.parts.Ledger.Intent(ctx, params.ID)
	var own *failure.Error
	if errors.As(err, &own) && own.Kind() != failure.Unknown {
		// Nothing was written: the preview stands.
		return nil, err
	}
	if err != nil || !intentResult.Granted {
		c.removed(ctx, params.ID)
		c.held = nil
		return nil, errUnconfirmed
	}
	c.held = &next
	files := next.Files()
	return &capabilityport.PreparedSubmission{
		Granted: true,
		Message: task.Compose(files),
		Files:   files,
		Verdict: verdict,
	}, nil
}
