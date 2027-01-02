package task

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (j *Filesystem) RecordProgress(ctx context.Context, p repoport.RecordProgressParams) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		op, snapshot, err := filesystemPending(image, p.OperationID)
		if err != nil {
			return false, err
		}
		if !task.Pending(snapshot.Task, op.Intent).Accepts(op.Lineage, p.Lineage) || image.reusesLaunch(op.Intent, p.Lineage) {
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

func (j *Filesystem) RejectUnstartedTask(ctx context.Context, before repoport.Snapshot) error {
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
		receipt := task.Receipt{
			State: task.Rejected,
			Code:  task.NotStarted,
		}
		next, err := task.Pending(current.Task, op.Intent).Apply(receipt)
		if err != nil {
			return false, err
		}
		return image.finish(before.Pending, receipt, next)
	})
}

func (j *Filesystem) FinishTask(ctx context.Context, p repoport.FinishTaskParams) error {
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

func (j *Filesystem) RecordObservation(ctx context.Context, p repoport.RecordObservationParams) error {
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
		if err := current.Task.CheckObservation(p.Task); err != nil {
			return false, err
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
