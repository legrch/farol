package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (r *Route) RecordEvent(ctx context.Context, e task.ExecutionEvent) error {
	o := r.owner
	o.write.lock()
	defer o.write.unlock()
	op, err := r.operation(ctx, e.DispatchID)
	if err != nil {
		return err
	}
	if op == nil || e.RunID != o.taskID {
		return domain.ErrIdentity
	}
	// Read the current publication token without changing admission. Fence can
	// invalidate it during IO; metadata never republishes a positive projection.
	o.gate.lock()
	version := o.version
	available := o.binding == r.binding && o.state != unavailable && o.state != absent
	o.gate.unlock()
	if !available {
		return domain.ErrUnavailable
	}
	if err := o.store.RecordEvent(ctx, e); err != nil {
		if err == domain.ErrUnknown {
			r.Fence()
		}
		return err
	}
	o.gate.lock()
	current := o.version == version && o.binding == r.binding && o.state != unavailable
	o.gate.unlock()
	if !current {
		return domain.ErrUnknown
	}
	return nil
}

func (r *Route) LookupRetained(ctx context.Context, id string) (*repo.OperationRecord, error) {
	op, err := r.owner.store.Lookup(ctx, id)
	if err != nil {
		r.Fence()
		return nil, domain.ErrUnknown
	}
	if op == nil {
		return nil, nil
	}
	b := op.Intent.Admission
	current := r.binding
	if op.Intent.TaskID != r.owner.taskID || b.OwnerID != current.OwnerID || b.SessionID != current.SessionID || b.ParticipantID != current.ParticipantID || b.TaskID != current.TaskID || b.TaskEpoch > current.TaskEpoch || b.TaskEpoch == current.TaskEpoch && b.TurnID != current.TurnID {
		return nil, domain.ErrIdentity
	}
	return op, nil // Retained access does not issue execution admission.
}
