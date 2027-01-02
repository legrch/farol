package prepared

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Finish removes the copies, keeps the conversation and then the result, once.
// Only the task whose Send was granted is finished: for another nothing is done.
// A run that is lost between the steps leaves the intent, which the next start
// takes for an unknown outcome.
func (c *Capability) Finish(ctx context.Context, cmd capabilityport.PreparedEnd) (*capabilityport.PreparedFinish, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	held := c.held
	if held == nil || held.ID() != cmd.ID || !held.Sent() {
		return nil, ErrUnavailable
	}
	c.held = nil
	result := &capabilityport.PreparedFinish{Removed: c.removed(ctx, cmd.ID)}
	ended := held.Answer(operation.Result{
		State:      cmd.State,
		Code:       cmd.Code,
		Deltas:     cmd.Deltas,
		Characters: cmd.Characters,
	}, result.Removed)
	if cmd.Page != nil {
		known, err := c.parts.Saved.Retain(ctx, capabilityport.RetainConversationParams{
			ID:      cmd.ID,
			Outcome: conversation.Outcome(cmd.State),
			Page:    *cmd.Page,
		})
		if result.SavedErr = err; err == nil {
			result.Saved = &known
		}
	}
	record, err := c.parts.Ledger.Retain(ctx, capabilityport.RetainLedgerParams{
		ID:             cmd.ID,
		Result:         ended,
		BeforeDispatch: false,
	})
	switch {
	case err != nil:
		result.RecordErr = err
	case !record.Keeps(held.ID(), held.Kind(), ended):
		result.RecordErr = errUnconfirmed
	default:
		result.Record = record
	}
	return result, nil
}
