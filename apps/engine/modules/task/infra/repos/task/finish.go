package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (j *Filesystem) Progress(ctx context.Context, p repo.ProgressParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		op, _, err := filesystemPending(image, p.OperationID)
		if err != nil {
			return false, err
		}
		if !filesystemProgress(op.Intent, p.Lineage) || !op.Lineage.Extend(p.Lineage, op.Intent.Binding.Provider) || image.reusesLaunch(op.Intent, p.Lineage) {
			return false, domain.ErrIdentity
		}
		if op.Lineage == p.Lineage {
			return false, nil
		}
		op.Lineage = p.Lineage
		image.Operations[p.OperationID] = op
		return true, nil
	})
}
func (op filesystemOperation) unstarted() bool {
	i := op.Intent
	return !op.Settled && i.Action == task.Create && i.Parent == (task.Parent{}) &&
		i.Binding.Provider == task.Codex && i.Admission.Valid() && op.Lineage == (task.Reference{})
}

func (j *Filesystem) RejectUnstarted(ctx context.Context, before repo.Snapshot) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		op, current, err := filesystemPending(image, before.Pending)
		if err != nil {
			return false, err
		}
		if current != before || !op.unstarted() {
			return false, domain.ErrConflict
		}
		receipt := task.Receipt{State: task.Rejected, Code: task.NotStarted}
		next, err := task.Pending(current.Task, op.Intent).Apply(receipt)
		if err != nil {
			return false, err
		}
		return image.finish(before.Pending, receipt, next)
	})
}

func (j *Filesystem) Finish(ctx context.Context, p repo.FinishParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		return image.finish(p.OperationID, p.Receipt, p.Task)
	})
}

func (image *filesystemImage) finish(id string, receipt task.Receipt, next task.Task) (bool, error) {
	if err := filesystemSettle(image, id, receipt, next); err != nil {
		return false, err
	}
	snapshot := image.Tasks[next.ID()]
	if snapshot.Revision == ^uint64(0) {
		return false, domain.ErrUnavailable
	}
	snapshot.Revision++
	image.Tasks[next.ID()] = snapshot
	return true, nil
}

func (j *Filesystem) Observe(ctx context.Context, p repo.ObserveParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		current, found := image.Tasks[p.Snapshot.Task.ID()]
		if !found || current != p.Snapshot {
			return false, domain.ErrConflict
		}
		if current.Pending != "" {
			return false, domain.ErrUnknown
		}
		if current.Task.Lifecycle() != task.Running {
			return false, domain.ErrState
		}
		if !p.Task.Lifecycle().Valid() || p.Task.Lifecycle() == task.Unknown || p.Task.Lifecycle() == task.Refused || !filesystemText(p.Task.Result()) {
			return false, domain.ErrInvalid
		}
		expected, err := current.Task.Observe(p.Task.Reference(), p.Task.Lifecycle(), p.Task.Result())
		if err != nil {
			return false, err
		}
		if p.Task != expected {
			return false, domain.ErrIdentity
		}
		if current.Revision == ^uint64(0) {
			return false, domain.ErrUnavailable
		}
		current.Task, current.Revision = p.Task, current.Revision+1
		image.Tasks[p.Task.ID()] = current
		if p.Task.Lifecycle().Terminal() {
			op := image.Operations[p.Task.DispatchID()]
			op.Receipt.Lifecycle, op.Receipt.Result = p.Task.Lifecycle(), p.Task.Result()
			image.Operations[p.Task.DispatchID()] = op
		}
		return true, nil
	})
}
func (j *Filesystem) Invalidate(ctx context.Context, before repo.Snapshot) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		current, found := image.Tasks[before.Task.ID()]
		if !found || current != before {
			return false, domain.ErrConflict
		}
		if !current.Task.Admission().Binding.Valid() {
			return false, domain.ErrIdentity
		}
		if current.Revision == ^uint64(0) {
			return false, domain.ErrUnavailable
		}
		current.Task = current.Task.Revoked()
		current.Revision++
		image.Tasks[before.Task.ID()] = current
		return true, nil
	})
}
