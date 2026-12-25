package container

// Integration fixtures exercise real provider projection, Owner and Service.
// The existing memory backing models atomic publication only, not native storage.
import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (j *taskRuntimeTestMemory) RecordEvent(_ context.Context, event task.ExecutionEvent) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op, ok := j.ops[event.DispatchID]
	if !ok {
		return task.ErrNotFound
	}
	ref := op.Lineage
	if op.Settled && op.Receipt.State == task.Known {
		ref = op.Receipt.Reference
	}
	if event.RunID != op.Intent.TaskID || event.Reference != ref || op.Settled && (op.Receipt.State != task.Known || op.Receipt.Lifecycle.Terminal()) {
		return task.ErrIdentity
	}
	next, err := op.Events.Append(event, op.Intent.Binding.Provider)
	if err != nil {
		return err
	}
	op.Events = next
	j.ops[event.DispatchID] = op
	if j.eventPublicationUnknown {
		return task.ErrUnknown
	}
	return nil
}
