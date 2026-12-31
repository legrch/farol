package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (j *Filesystem) Progress(ctx context.Context, id string, ref task.Reference) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		op, _, err := filesystemPending(image, id)
		if err != nil {
			return false, err
		}
		if !filesystemProgress(op.Intent, ref) || !op.Lineage.Extend(ref, op.Intent.Binding.Provider) || image.reusesLaunch(op.Intent, ref) {
			return false, domain.ErrIdentity
		}
		if op.Lineage == ref {
			return false, nil
		}
		op.Lineage = ref
		image.Operations[id] = op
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

func (j *Filesystem) Finish(ctx context.Context, id string, receipt task.Receipt, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		return image.finish(id, receipt, next)
	})
}

func (image *filesystemImage) finish(id string, receipt task.Receipt, next task.Task) (bool, error) {
	if err := filesystemSettle(image, id, receipt, next); err != nil {
		return false, err
	}
	snapshot := image.Tasks[next.ID]
	if snapshot.Revision == ^uint64(0) {
		return false, domain.ErrUnavailable
	}
	snapshot.Revision++
	image.Tasks[next.ID] = snapshot
	return true, nil
}

func (j *Filesystem) Observe(ctx context.Context, before repo.Snapshot, next task.Task) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		current, found := image.Tasks[before.Task.ID]
		if !found || current != before {
			return false, domain.ErrConflict
		}
		if current.Pending != "" {
			return false, domain.ErrUnknown
		}
		if current.Task.Lifecycle != task.Running {
			return false, domain.ErrState
		}
		if !next.Lifecycle.Valid() || next.Lifecycle == task.Unknown || next.Lifecycle == task.Refused || !filesystemText(next.Result) {
			return false, domain.ErrInvalid
		}
		expected, err := current.Task.Observe(next.Reference, next.Lifecycle, next.Result)
		if err != nil {
			return false, err
		}
		if next != expected {
			return false, domain.ErrIdentity
		}
		if current.Revision == ^uint64(0) {
			return false, domain.ErrUnavailable
		}
		current.Task, current.Revision = next, current.Revision+1
		image.Tasks[next.ID] = current
		if next.Lifecycle.Terminal() {
			op := image.Operations[next.DispatchID]
			op.Receipt.Lifecycle, op.Receipt.Result = next.Lifecycle, next.Result
			image.Operations[next.DispatchID] = op
		}
		return true, nil
	})
}
func (j *Filesystem) Invalidate(ctx context.Context, before repo.Snapshot) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.update(ctx, func(image *filesystemImage) (bool, error) {
		current, found := image.Tasks[before.Task.ID]
		if !found || current != before {
			return false, domain.ErrConflict
		}
		if !current.Task.Admission.Binding.Valid() {
			return false, domain.ErrIdentity
		}
		if current.Revision == ^uint64(0) {
			return false, domain.ErrUnavailable
		}
		current.Task.Admission.State = task.AdmissionRevoked
		current.Revision++
		image.Tasks[before.Task.ID] = current
		return true, nil
	})
}
