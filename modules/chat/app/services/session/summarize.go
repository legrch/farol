package session

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/session"
)

const (
	// observationFailed is recorded when the summarizer could not say.
	observationFailed = "SUMMARY_OBSERVATION_FAILED"
	// engineNotSelected: a compaction selects the current engine only. Another
	// needs its own selection, durable before the summary is asked for.
	engineNotSelected = "SUMMARY_ENGINE_NOT_SELECTED"
	currentEngine     = "current_chatgpt"
)

// turnOver says of the code a session is blocked with that only a completed
// turn gives it: nothing of that summary is still running.
func turnOver(code string) bool {
	switch code {
	case session.ContentInvalid.Error(), session.ContentOversized.Error(), session.QuestionsOverflow.Error(),
		// A refusal of the checkpoint that came with the turn's answer.
		session.EnvelopeInvalid.Error(), session.ProviderMismatch.Error(), session.SummarizerMismatch.Error(),
		session.BindingMismatch.Error(), session.SourceMismatch.Error(),
		summaryCursorMissing, summaryCleanupFailed:
		return true
	}
	return false
}

// advance takes an admitted compaction from where it stands as far as it can.
func (c *Compaction) advance(ctx context.Context, cmd CompactCommand, current session.Session, grant session.Grant) (*CompactResult, error) {
	save := c.persist(ctx, &current, grant)
	if current.Phase == session.Active {
		if err := save(current.BeginCompaction(cmd.Request)); err != nil {
			return nil, err
		}
	}
	// The summary is sent only by the call that records it was asked for.
	// Every later one, here or after a restart, observes.
	send := false
	if current.Phase == session.Quiescing {
		if err := save(current.RequestCheckpoint()); err != nil {
			return nil, err
		}
		send = true
	}
	if current.Phase == session.CheckpointRequested {
		ask, ok := summaryAsk(current)
		if !ok {
			return nil, TransitionFailed
		}
		call := c.deps.Summarizer.Observe
		if send {
			call = c.deps.Summarizer.Request
		}
		receipt, err := call(ctx, ask)
		switch {
		case errors.Is(err, client.ErrSummaryUnread):
			// Nothing terminal is stored: the next run observes again.
			return nil, StoreFailed
		case err != nil:
			receipt = session.SummaryReceipt{Outcome: session.ReceiptUnknown, Code: observationFailed}
		}
		result, err := c.summarized(ctx, &current, grant, receipt)
		if err != nil || result.Checkpoint == nil {
			return result, err
		}
	}
	if current.Phase == session.Validated {
		if current.Operation == nil || current.Operation.CheckpointID == nil {
			return nil, TransitionFailed
		}
		stored, found, err := c.deps.Store.Checkpoint(context.WithoutCancel(ctx), current.Binding, *current.Operation.CheckpointID)
		switch {
		case err != nil:
			return nil, StoreFailed
		case found && !matches(current, stored):
			return nil, StoreFailed
		case found:
			// The write that named it may not have been proven: nothing is
			// handed off until writing it again is.
			if c.deps.Store.PutCheckpoint(context.WithoutCancel(ctx), stored) != nil {
				return nil, StoreFailed
			}
			if err := save(current.MarkCheckpointStored()); err != nil {
				return nil, err
			}
		default:
			// The checkpoint was validated and not written: its content can
			// only come from the summarizer again.
			ask, ok := summaryAsk(current)
			if !ok {
				return nil, TransitionFailed
			}
			receipt, err := c.deps.Summarizer.Observe(ctx, ask)
			if err != nil {
				return nil, StoreFailed
			}
			result, err := c.summarized(ctx, &current, grant, receipt)
			if err != nil || result.Checkpoint == nil {
				return result, err
			}
		}
	}
	return c.handoff(ctx, current, grant)
}

func summaryAsk(s session.Session) (session.SummaryAsk, bool) {
	if s.Operation == nil {
		return session.SummaryAsk{}, false
	}
	return session.SummaryAsk{
		Binding: s.Binding, Epoch: s.Epoch, Request: s.Operation.Request, ParentCheckpointID: s.LastCheckpointID,
	}, true
}

// matches reports whether a stored checkpoint is the one the session validated.
func matches(s session.Session, c session.Envelope) bool {
	return s.Phase == session.Validated && identifies(s, c)
}

// identifies reports whether a checkpoint is the one of the open operation.
func identifies(s session.Session, c session.Envelope) bool {
	o := s.Operation
	return o != nil && o.CheckpointID != nil && *o.CheckpointID == c.CheckpointID &&
		o.OperationID == c.OperationID && o.Source == c.Source && o.SourceBoundary == c.SourceBoundary &&
		s.Epoch == c.Epoch && equal(s.LastCheckpointID, c.ParentCheckpointID) && s.Binding == c.Binding
}

func equal(a, b *string) bool { return a == b || (a != nil && b != nil && *a == *b) }

// summarized records what the summarizer said. A result with a checkpoint is
// one that was stored; one without ends this run.
func (c *Compaction) summarized(ctx context.Context, current *session.Session, grant session.Grant, receipt session.SummaryReceipt) (*CompactResult, error) {
	save := c.persist(ctx, current, grant)
	ended := func(next session.Session, refusal error) (*CompactResult, error) {
		if err := save(next, refusal); err != nil {
			return nil, err
		}
		return &CompactResult{Session: *current}, nil
	}
	if receipt.Outcome == session.ReceiptNotSubmitted {
		return ended(current.RestoreActiveBeforeSummaryDispatch())
	}
	if current.Operation != nil && current.Operation.SummaryDispatch == session.NotObserved {
		if err := save(current.MarkSummaryDispatchObserved()); err != nil {
			return nil, err
		}
	}
	switch receipt.Outcome {
	case session.ReceiptBlocked:
		result, err := ended(current.BlockContext(receipt.Code))
		if ask, ok := summaryAsk(*current); ok && err == nil && turnOver(receipt.Code) {
			// Stored blocked, nothing sends it again. A cleanup that fails
			// leaves the fence up for the next start.
			_ = c.deps.Summarizer.Conclude(context.WithoutCancel(ctx), ask)
		}
		return result, err
	case session.ReceiptCompleted:
	case session.ReceiptUnknown:
		return ended(current.MarkOutcomeUnknown(receipt.Code))
	default:
		return ended(current.MarkOutcomeUnknown(observationFailed))
	}
	content, err := session.ValidateContent(receipt.Content, c.deps.MaximumContent)
	if err != nil {
		return ended(current.BlockContext(err.Error()))
	}
	id := ""
	if o := current.Operation; o != nil && o.CheckpointID != nil {
		id = *o.CheckpointID
	} else if id, err = c.deps.IDs.Checkpoint(); err != nil {
		return nil, StoreFailed
	}
	checkpoint, err := session.NewEnvelope(*current, content, session.Metadata{
		CheckpointID: id, ProviderOperationID: receipt.ProviderOperationID, ParentCheckpointID: current.LastCheckpointID,
		SourceCursor: receipt.SourceCursor, CreatedAt: float64(c.deps.Clock.Now().UnixMilli()),
	})
	if err != nil {
		return nil, TransitionFailed
	}
	if receipt.Summarizer != nil {
		if !currentSummarizer(receipt.Summarizer) {
			return ended(current.BlockContext(engineNotSelected))
		}
		attached, err := session.AttachSummarizer(checkpoint, receipt.Summarizer, c.deps.MaximumContent)
		if err != nil {
			return ended(current.BlockContext(err.Error()))
		}
		checkpoint = attached
	}
	if current.Phase == session.CheckpointRequested {
		if err := save(current.RecordValidatedCheckpoint(checkpoint.Identity())); err != nil {
			return nil, err
		}
	}
	if c.deps.Store.PutCheckpoint(context.WithoutCancel(ctx), checkpoint) != nil {
		return nil, StoreFailed
	}
	if err := save(current.MarkCheckpointStored()); err != nil {
		return nil, err
	}
	return &CompactResult{Session: *current, Checkpoint: &checkpoint}, nil
}

func currentSummarizer(value any) bool {
	object, _ := value.(session.Object)
	for _, member := range object {
		if member.Name == "engine" {
			return member.Value == currentEngine
		}
	}
	return false
}
