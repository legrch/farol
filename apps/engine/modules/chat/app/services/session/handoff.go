package session

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// What is recorded when a port could not say.
const (
	preflightFailed   = "HOST_HANDOFF_PREFLIGHT_FAILED"
	handoffUnknown    = "HOST_HANDOFF_UNKNOWN"
	retirementUnknown = "SOURCE_RETIREMENT_UNKNOWN"
)

// handoff hands a stored checkpoint to the host, retires the source once the
// host confirms and begins the next epoch.
func (c *Compaction) handoff(ctx context.Context, current session.Session, grant session.Grant) (*CompactResult, error) {
	save := c.persist(ctx, &current, grant)
	ended := func(next session.Session, refusal error) (*CompactResult, error) {
		if err := save(next, refusal); err != nil {
			return nil, err
		}
		return &CompactResult{Session: current}, nil
	}
	if current.Phase == session.Blocked || current.Phase == session.OutcomeUnknown {
		// Only a retirement that failed is taken up again.
		resumed, err := current.ResumeSourceRetirementCleanup()
		if err != nil {
			return &CompactResult{Session: current}, nil
		}
		if err := save(resumed, nil); err != nil {
			return nil, err
		}
	}
	// The one way back is a host that says nothing was offered; the pass after
	// it offers, and an offer never leads back.
	var checkpoint session.Envelope
	for current.Phase == session.DurablyStored || current.Phase == session.HandoffOffered {
		var err error
		if checkpoint, err = c.required(ctx, current); err != nil {
			return nil, err
		}
		var receipt session.Receipt
		if current.Phase == session.DurablyStored {
			ready, err := c.deps.Host.Preflight(ctx, checkpoint)
			if err != nil {
				// The host was not heard: nothing is decided about the
				// checkpoint, which stays stored for the next request.
				return nil, Code(preflightFailed)
			}
			if ready.Outcome != session.ReceiptReady {
				return ended(current.BlockContext(ready.Code))
			}
			if err := save(current.OfferCheckpointHandoff()); err != nil {
				return nil, err
			}
			receipt, err = c.deps.Host.Offer(ctx, checkpoint)
			if err != nil {
				receipt = session.Receipt{Outcome: session.ReceiptUnknown, Code: handoffUnknown}
			}
		} else {
			receipt, err = c.deps.Host.Reconcile(ctx, checkpoint)
			if err != nil {
				receipt = session.Receipt{Outcome: session.ReceiptUnknown, Code: handoffUnknown}
			}
			if receipt.Outcome == session.ReceiptNotOffered {
				if err := save(current.RestoreStoredBeforeHostOffer()); err != nil {
					return nil, err
				}
				continue
			}
		}
		switch receipt.Outcome {
		case session.ReceiptAwaiting, session.ReceiptNotOffered:
			return &CompactResult{Session: current, Checkpoint: &checkpoint}, nil
		case session.ReceiptBlocked:
			return ended(current.BlockContext(receipt.Code))
		case session.ReceiptUnknown:
			return ended(current.MarkOutcomeUnknown(receipt.Code))
		case session.ReceiptConfirmed:
			if err := save(current.ConfirmHostContext(receipt.HostContextRef)); err != nil {
				return nil, err
			}
		default:
			return nil, TransitionFailed
		}
	}
	switch current.Phase {
	case session.HostContextConfirmed:
		return c.retire(ctx, current, grant)
	case session.OldEpochRetired:
		if err := save(current.ActivateNextEpoch()); err != nil {
			return nil, err
		}
		return c.withCheckpoint(ctx, current, current.LastCheckpointID)
	}
	return &CompactResult{Session: current}, nil
}

// required is the stored checkpoint of the open operation, whatever its phase.
func (c *Compaction) required(ctx context.Context, current session.Session) (session.Envelope, error) {
	var id *string
	if current.Operation != nil {
		id = current.Operation.CheckpointID
	}
	checkpoint, err := c.checkpoint(ctx, current.Binding, id)
	if err == nil && !identifies(current, checkpoint) {
		return session.Envelope{}, StoreFailed
	}
	return checkpoint, err
}

func (c *Compaction) retire(ctx context.Context, current session.Session, grant session.Grant) (*CompactResult, error) {
	save := c.persist(ctx, &current, grant)
	// A retirement cannot be taken back: the host must have said it holds the
	// context, and the summary behind it must have arrived.
	if o := current.Operation; o == nil || o.HostContextRef == nil || o.SummaryDispatch != session.ResultReceived {
		return nil, TransitionFailed
	}
	checkpoint, err := c.required(ctx, current)
	if err != nil {
		return nil, err
	}
	receipt, err := c.deps.Retirement.Retire(ctx, session.RetirementAsk{
		Binding: current.Binding, Epoch: current.Epoch, OperationID: current.Operation.OperationID,
	})
	switch {
	case errors.Is(err, client.ErrSummaryUnread):
		// Nothing was retired: it is asked again.
		return nil, StoreFailed
	case err != nil:
		receipt = session.Receipt{Outcome: session.ReceiptUnknown, Code: retirementUnknown}
	}
	switch receipt.Outcome {
	case session.ReceiptRetired:
	case session.ReceiptBlocked:
		if err := save(current.BlockContext(receipt.Code)); err != nil {
			return nil, err
		}
		return &CompactResult{Session: current}, nil
	default:
		if err := save(current.MarkOutcomeUnknown(receipt.Code)); err != nil {
			return nil, err
		}
		return &CompactResult{Session: current}, nil
	}
	if err := save(current.MarkOldEpochRetired()); err != nil {
		return nil, err
	}
	if err := save(current.ActivateNextEpoch()); err != nil {
		return nil, err
	}
	return &CompactResult{Session: current, Checkpoint: &checkpoint}, nil
}
