package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// recordExecution is the selected provider's sink for what it observed of a
// dispatch, not a public caller tool. No event can settle a mutation or replace
// deterministic terminal evidence.
func (t *turn) recordExecution(ctx context.Context, e task.ExecutionEvent) error {
	if !task.ID(e.RunID) || !task.ID(e.DispatchID) || e.RunID != t.selected.TaskID {
		return domain.ErrInvalid
	}
	op, err := t.route.FindOperation(ctx, e.DispatchID)
	if err != nil {
		return domain.ErrUnknown
	}
	if op == nil {
		return domain.ErrNotFound
	}
	if op.Intent.TaskID != e.RunID || !e.Valid(op.Intent.Binding.Provider) || e.Sequence != 0 || op.Intent.Action != task.Create && op.Intent.Action != task.Continue {
		return domain.ErrIdentity
	}
	ref := op.Lineage
	if op.Settled && op.Receipt.State == task.Known {
		ref = op.Receipt.Reference
	}
	if ref != e.Reference {
		return domain.ErrIdentity
	}
	if op.Settled && op.Receipt.State != task.Known {
		return domain.ErrState
	}
	if err := t.recheck(ctx, op.Intent.Binding); err != nil {
		return err
	}
	if op.Settled && op.Receipt.Lifecycle.Terminal() {
		return nil // Ignore exact late metadata AFTER authority recheck.
	}
	if err := t.route.RecordEvent(ctx, e); err != nil {
		t.fence()
		return err
	}
	return t.recheck(ctx, op.Intent.Binding)
}
