package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (j *Filesystem) RecordEvent(ctx context.Context, e task.ExecutionEvent) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		op, ok := image.Operations[e.DispatchID]
		if !ok {
			return false, domain.ErrNotFound
		}
		i := op.Intent
		ref := op.Lineage
		if op.Settled && op.Receipt.State == task.Known {
			ref = op.Receipt.Reference
		}
		if i.TaskID != e.RunID || e.Reference != ref || !e.Valid(i.Binding.Provider) || i.Action != task.Create && i.Action != task.Continue && i.Action != task.Resume {
			return false, domain.ErrIdentity
		}
		if op.Settled && (op.Receipt.State != task.Known || op.Receipt.Lifecycle.Terminal()) {
			return false, domain.ErrState
		}
		if !op.Events.Valid(i.TaskID, i.OperationID, i.Binding.Provider, ref) {
			return false, domain.ErrUnknown
		}
		next, err := op.Events.Append(e, i.Binding.Provider)
		if err != nil {
			return false, err
		}
		if next.LastSequence == op.Events.LastSequence && next.LastSource == op.Events.LastSource {
			return false, nil
		}
		op.Events = next
		image.Operations[e.DispatchID] = op
		return true, nil
	})
}
