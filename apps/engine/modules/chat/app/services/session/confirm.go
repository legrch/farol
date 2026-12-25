package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Signal is how the host told that it took a compaction.
type Signal string

const (
	TurnCompleted   Signal = "turn_completed"
	ThreadCompacted Signal = "thread_compacted"
)

// ConfirmCommand is the host's word about a turn it compacted in. ItemID is nil
// when the signal names no item, which a completed turn may not do.
type ConfirmCommand struct {
	ThreadID, TurnID, ModelID string
	ItemID                    *string
	Signal                    Signal
}

// ConfirmResult is the session after the confirmation.
type ConfirmResult struct{ Session session.Session }

// Confirm takes the host's confirmation of the compaction its turn asked for
// and finishes it. A repeated one finds it finished.
func (c *Continuity) Confirm(ctx context.Context, cmd ConfirmCommand) (*ConfirmResult, error) {
	binding := c.binding(cmd.ThreadID, cmd.ModelID)
	_, valid := session.ReadBinding(binding.Value())
	item, known := any(nil), cmd.Signal == TurnCompleted || cmd.Signal == ThreadCompacted
	if cmd.ItemID != nil {
		item, valid = *cmd.ItemID, valid && session.Named(*cmd.ItemID)
	}
	if !valid || !known || !session.Named(cmd.TurnID) || (cmd.Signal == TurnCompleted && cmd.ItemID == nil) {
		return nil, ReconciliationFailed
	}
	end, err := c.turn(ctx, cmd.ThreadID)
	if err != nil {
		return nil, err
	}
	defer end()

	current, found, err := c.deps.Store.Load(ctx, binding)
	if err != nil || !found || current.Binding != binding {
		return nil, ReconciliationFailed
	}
	request := current.LastCompletedRequest
	if current.Operation != nil {
		request = &current.Operation.Request
	}
	if request == nil || operationID(cmd.ThreadID, cmd.TurnID, request.SourceBoundary) != request.OperationID {
		return nil, ReconciliationFailed
	}
	id := current.LastCheckpointID
	if o := current.Operation; o != nil && o.CheckpointID != nil {
		id = o.CheckpointID
	}
	if id == nil {
		return nil, ReconciliationFailed
	}
	checkpoint, found, err := c.deps.Store.Checkpoint(ctx, binding, *id)
	if err != nil || !found || checkpoint.Binding != binding || checkpoint.OperationID != request.OperationID ||
		checkpoint.SourceBoundary != request.SourceBoundary {
		return nil, ReconciliationFailed
	}
	if current.Phase == session.Active && is(current.LastCompletedOperationID, request.OperationID) {
		if err := c.finished(ctx, checkpoint); err != nil {
			return nil, err
		}
		return &ConfirmResult{Session: current}, nil
	}
	if current.Operation == nil {
		return nil, ReconciliationFailed
	}
	c.confirmed(checkpoint.CheckpointID, "host-"+digest(cmd.ThreadID, cmd.TurnID, item, string(cmd.Signal), checkpoint.CheckpointID))
	compacted, err := c.compaction.Compact(ctx, CompactCommand{Binding: binding, Request: current.Operation.Request})
	if err != nil || compacted.Session.Phase != session.Active ||
		!is(compacted.Session.LastCompletedOperationID, request.OperationID) {
		return nil, ReconciliationFailed
	}
	if err := c.finished(ctx, checkpoint); err != nil {
		return nil, err
	}
	return &ConfirmResult{Session: compacted.Session}, nil
}
