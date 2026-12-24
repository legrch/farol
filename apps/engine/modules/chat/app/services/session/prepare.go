package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// PrepareCommand is what an ordinary turn of the host says of itself before it
// is submitted: its thread and model, and the compaction its input carries.
type PrepareCommand struct {
	ThreadID, TurnID, ModelID string
	Replay                    session.Replay
	// Gone says the thread is no live task of the product.
	Gone bool
}

// PrepareResult is the context the turn must carry. CheckpointID is empty when
// the thread has none; Context is nil too once a turn has delivered it.
type PrepareResult struct {
	CheckpointID string
	Context      *session.Envelope
}

// Prepare admits an ordinary turn, or refuses it: a turn after a compaction
// goes out with the exact checkpoint of its epoch, or not at all. A marker the
// host sends back for an offered handoff confirms it, and finishes one that
// stopped after that.
func (c *Continuity) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	if !bounded(cmd.ThreadID, cmd.TurnID, cmd.ModelID) {
		return nil, RequestInvalid
	}
	// A turn is not held behind a compaction of its thread: it is refused
	// before anything is sent.
	end, idle := c.idle(cmd.ThreadID)
	if !idle {
		return nil, ReconciliationFailed
	}
	defer end()
	binding := c.binding(cmd.ThreadID, cmd.ModelID)
	replay := cmd.Replay
	// A thread that is no live task starts under first-turn rules before the
	// store is asked. One that carries a marker names a checkpoint no live task
	// owns.
	if cmd.Gone || (c.deps.Live != nil && !c.deps.Live(binding.TaskID)) {
		switch replay.Code {
		case "":
			return nil, CheckpointInvalid
		case string(CheckpointNotFound):
			return &PrepareResult{}, nil
		}
		return nil, Code(replay.Code)
	}
	switch replay.Code {
	case "":
		return c.transported(ctx, cmd, binding)
	case string(CheckpointNotFound):
		return c.unmarked(ctx, binding)
	}
	return nil, Code(replay.Code)
}

// unmarked prepares a turn that carries no marker. Being active proves nothing
// about what the model holds, so the checkpoint of this epoch goes with it: a
// host that kept its confirmation to itself, or a turn after one that was
// refused before submission. Nothing older or looser is ever chosen.
func (c *Continuity) unmarked(ctx context.Context, binding session.Binding) (*PrepareResult, error) {
	c.settle(ctx, binding)
	// A compaction the host confirmed is finished here too: a turn after it
	// need not carry its marker. What cannot be finished is judged as it is.
	if current, found, err := c.deps.Store.Load(ctx, binding); err == nil && found &&
		current.Binding == binding && confirmedByHost(current) {
		_ = c.finish(ctx, current, "")
	}
	current, found, err := c.deps.Store.Load(ctx, binding)
	switch {
	case err != nil:
		return nil, ReconciliationFailed
	case !found:
		return &PrepareResult{}, nil
	case current.Binding != binding:
		return nil, ForeignBinding
	}
	if code := classified(current); code != "" {
		return nil, code
	}
	// A compaction the host was never heard to take changed nothing it holds:
	// the thread goes on as it stood.
	if current.Phase != session.Active && !current.Unconfirmed() {
		return nil, ReconciliationFailed
	}
	if current.LastCheckpointID == nil {
		return &PrepareResult{}, nil
	}
	checkpoint, found, err := c.deps.Store.Checkpoint(ctx, binding, *current.LastCheckpointID)
	if err != nil {
		return nil, ReconciliationFailed
	}
	completed, operation := current.LastCompletedRequest, current.LastCompletedOperationID
	if !found || completed == nil || operation == nil || checkpoint.Binding != binding ||
		checkpoint.OperationID != *operation || !answers(checkpoint, *completed) || checkpoint.Epoch+1 != current.Epoch {
		return nil, CheckpointInvalid
	}
	return c.deliverable(checkpoint), nil
}

// transported prepares a turn that carries the marker of a checkpoint.
func (c *Continuity) transported(ctx context.Context, cmd PrepareCommand, binding session.Binding) (*PrepareResult, error) {
	sent := cmd.Replay.Checkpoint
	if sent.Binding != binding {
		return nil, ForeignBinding
	}
	c.settle(ctx, binding)
	current, found, err := c.deps.Store.Load(ctx, binding)
	if err != nil {
		return nil, ReconciliationFailed
	}
	checkpoint, stored, err := c.deps.Store.Checkpoint(ctx, binding, sent.CheckpointID)
	if err != nil {
		return nil, ReconciliationFailed
	}
	source, kept, err := c.deps.Store.Source(ctx, binding, sent.OperationID)
	if err != nil {
		return nil, ReconciliationFailed
	}
	exact := found && current.Binding == binding && stored && spelled(checkpoint.Value()) == spelled(sent.Value())
	// Every later turn of the epoch still carries the compaction in the host's
	// history. It is admitted, and the context goes with it until one turn has
	// completed with it.
	if exact && (current.Phase == session.Active || current.Unconfirmed()) && is(current.LastCheckpointID, sent.CheckpointID) &&
		is(current.LastCompletedOperationID, sent.OperationID) {
		return c.deliverable(checkpoint), nil
	}
	offered := current.Operation
	if !exact || !finishable(current) || offered == nil ||
		!is(offered.CheckpointID, sent.CheckpointID) || offered.OperationID != sent.OperationID ||
		!kept || source.Binding != binding || source.OperationID != checkpoint.OperationID ||
		source.Source != checkpoint.Source || source.SourceBoundary != checkpoint.SourceBoundary ||
		source.Variant != cmd.Replay.Origin {
		return nil, CheckpointInvalid
	}
	// Past the offer the host's confirmation is already recorded.
	if current.Phase == session.HandoffOffered {
		c.confirmed(checkpoint.CheckpointID, "host-"+digest(cmd.ThreadID, cmd.TurnID, checkpoint.CheckpointID))
	}
	compacted, err := c.compaction.Compact(ctx, CompactCommand{
		Binding: checkpoint.Binding,
		Request: session.Request{OperationID: checkpoint.OperationID, Source: checkpoint.Source, SourceBoundary: checkpoint.SourceBoundary},
	})
	if err != nil {
		return nil, ReconciliationFailed
	}
	if code := classified(compacted.Session); code != "" {
		return nil, code
	}
	if compacted.Session.Phase != session.Active || !is(compacted.Session.LastCompletedOperationID, checkpoint.OperationID) {
		return nil, ReconciliationFailed
	}
	if err := c.finished(ctx, checkpoint); err != nil {
		return nil, err
	}
	return c.deliverable(checkpoint), nil
}

// finishable reports whether an offered compaction can be finished without
// offering or summarizing again.
func finishable(s session.Session) bool {
	switch s.Phase {
	case session.HandoffOffered, session.HostContextConfirmed, session.OldEpochRetired:
		return true
	}
	_, err := s.ResumeSourceRetirementCleanup()
	return err == nil
}

func is(value *string, want string) bool { return value != nil && *value == want }

func (c *Continuity) confirmed(checkpointID, reference string) {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	c.confirmations[checkpointID] = reference
}

// finished drops the original of a completed compaction and what the host
// confirmed of it.
func (c *Continuity) finished(ctx context.Context, checkpoint session.Envelope) error {
	if c.deps.Store.DeleteSource(context.WithoutCancel(ctx), checkpoint.Binding, checkpoint.OperationID) != nil {
		return ReconciliationFailed
	}
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	delete(c.confirmations, checkpoint.CheckpointID)
	return nil
}

func (c *Continuity) deliverable(checkpoint session.Envelope) *PrepareResult {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	result := &PrepareResult{CheckpointID: checkpoint.CheckpointID}
	if !c.delivered[checkpoint.CheckpointID] {
		result.Context = &checkpoint
	}
	return result
}

// DeliverCommand says a turn that carried a checkpoint's context completed.
type DeliverCommand struct{ CheckpointID string }

// DeliverResult is empty.
type DeliverResult struct{}

// Deliver stops the context from going out again, for this process.
func (c *Continuity) Deliver(_ context.Context, cmd DeliverCommand) (*DeliverResult, error) {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	if cmd.CheckpointID != "" {
		c.delivered[cmd.CheckpointID] = true
	}
	return &DeliverResult{}, nil
}
