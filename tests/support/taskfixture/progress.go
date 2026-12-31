package taskfixture

// Integration fixtures exercise real provider projection, Owner and Service.
// The existing memory backing models atomic publication only, not native storage.
import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (j *TaskRuntimeTestMemory) RecordEvent(_ context.Context, event task.ExecutionEvent) error {
	j.Mu.Lock()
	defer j.Mu.Unlock()
	op, ok := j.Ops[event.DispatchID]
	if !ok {
		return domain.ErrNotFound
	}
	ref := op.Lineage
	if op.Settled && op.Receipt.State == task.Known {
		ref = op.Receipt.Reference
	}
	if event.RunID != op.Intent.TaskID || event.Reference != ref || op.Settled && (op.Receipt.State != task.Known || op.Receipt.Lifecycle.Terminal()) {
		return domain.ErrIdentity
	}
	next, err := op.Events.Append(event, op.Intent.Binding.Provider)
	if err != nil {
		return err
	}
	op.Events = next
	j.Ops[event.DispatchID] = op
	if j.EventPublicationUnknown {
		return domain.ErrUnknown
	}
	return nil
}
