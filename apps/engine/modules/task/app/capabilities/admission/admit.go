package admission

import (
	"context"
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (r *Route) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	return r.admit(ctx, p, r.owner.store.AdmitTask)
}

func (r *Route) AdmitStop(ctx context.Context, p repoport.AdmitStopParams) (*repoport.Admission, error) {
	stop := repoport.AdmitTaskParams{
		Intent:   p.Intent,
		Revision: p.Revision,
		Prepared: p.Prepared,
	}
	return r.admit(ctx, stop, func(ctx context.Context, stop repoport.AdmitTaskParams) (*repoport.Admission, error) {
		return r.owner.store.AdmitStop(ctx, repoport.AdmitStopParams{
			Intent:   stop.Intent,
			Revision: stop.Revision,
			Prepared: stop.Prepared,
			Replaced: p.Replaced,
		})
	})
}

func (r *Route) admit(ctx context.Context, p repoport.AdmitTaskParams, store func(context.Context, repoport.AdmitTaskParams) (*repoport.Admission, error)) (*repoport.Admission, error) {
	intent, revision, prepared := p.Intent, p.Revision, p.Prepared
	o := r.owner
	o.write.Lock()
	defer o.write.Unlock()
	if intent.TaskID != o.taskID || intent.Admission != r.binding || prepared.ID() != o.taskID || prepared.Admission().Binding != r.binding {
		return nil, domain.ErrIdentity
	}
	if op, err := r.operation(ctx, intent.OperationID); err != nil {
		return nil, err
	} else if op != nil {
		// An existing intent is a read receipt, never an activation/retry.
		if op.Intent != intent {
			return nil, domain.ErrConflict
		}
		snap, err := r.FindTask(ctx, o.taskID)
		if err != nil {
			return nil, err
		}
		if snap == nil {
			r.Fence()
			return nil, domain.ErrUnknown
		}
		return &repoport.Admission{
			Operation: *op,
			Snapshot:  *snap,
		}, nil
	}
	before, err := r.FindTask(ctx, o.taskID)
	if err != nil {
		return nil, err
	}
	launch := intent.Action == task.Create || intent.Action == task.Continue || intent.Action == task.Resume
	if launch {
		if prepared.Admission().State != task.AdmissionActive {
			return nil, domain.ErrState
		}
		if intent.Action == task.Create {
			if before != nil {
				return nil, domain.ErrConflict
			}
		} else if before == nil || !before.Task.CanAdvance(r.binding, before.Pending) {
			return nil, domain.ErrState
		}
	} else if before == nil || before.Task.Admission().Binding != r.binding {
		return nil, domain.ErrIdentity
	}
	version, err := r.begin(launch, intent.Action == task.Cancel, intent.Action == task.Message)
	if err != nil {
		return nil, err
	}
	admitted, err := store(ctx, p)
	if intent.Action == task.Message && errors.Is(err, domain.ErrFull) {
		// Refused before the write, so the turn is as it was. The gate opens again
		// only where begin found it open, and not once anything else closed it.
		r.published(version, task.AdmissionActive, false)
		return nil, err
	}
	if launch && errors.Is(err, domain.ErrBusy) {
		// Refused before the write too: the turn never began, and may once the folder
		// is free.
		was := task.AdmissionBinding{}
		if before != nil {
			was = before.Task.Admission().Binding
		}
		r.unbegun(version, was)
		return nil, err
	}
	if err != nil {
		r.Fence()
		return nil, err
	}
	if admitted == nil || admitted.Operation.Intent != intent || admitted.Snapshot.Task.ID() != o.taskID ||
		admitted.Snapshot.Task.Admission() != prepared.Admission() || (admitted.Claimed &&
		(admitted.Snapshot.Task != prepared || admitted.Snapshot.Pending != intent.OperationID ||
			admitted.Snapshot.Revision <= revision || admitted.Operation.Settled)) {
		r.Fence()
		return nil, domain.ErrUnknown
	}
	// A cancellation is claimed even when its route was fenced or revoked during
	// this write, as Sendable sends it over such a route: withheld here, it would
	// stay pending while the provider keeps running. An effect without a parent is
	// claimed too: Sendable refuses it over this route, and its service then settles it
	// as not sent, where the pending intent of a Chat keeps its fence.
	if admitted.Claimed && !r.published(version, prepared.Admission().State, launch) && intent.Action != task.Cancel && intent.Parent != (task.Parent{}) {
		return nil, domain.ErrUnknown
	}
	return admitted, nil
}
