package task

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Keep the release for repeated replies. Only an unproved start still
// waives occupancy, even while the receipt remains uncertain.
func (op filesystemOperation) waivedAt() uint64 {
	if op.Lineage.Complete(task.Codex) {
		return 0
	}
	return op.Released.At
}

// The window echoes an opaque fingerprint of both exact bindings. It need
// not receive provider settings, physical identities or admission details.
func (op filesystemOperation) target(revision uint64) task.Release {
	i := op.Intent
	encoded, _ := json.Marshal(struct {
		Binding   task.Binding
		Admission admissionRow
	}{i.Binding, admissionRow(i.Admission)})
	return task.Release{
		TaskID:      i.TaskID,
		OperationID: i.OperationID,
		Binding:     digest.Of(encoded),
		Revision:    revision,
	}
}

func (j *Filesystem) ReleaseTask(ctx context.Context, p repoport.ReleaseTaskParams) (uint64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var recorded uint64
	err := j.update(ctx, func(image *filesystemImage) (bool, error) {
		op, found := image.Operations[p.Target.OperationID]
		if !found || op.Intent.Parent != (task.Parent{}) || op.Intent.Admission.OwnerID != p.Owner {
			return false, domain.ErrNotFound
		}
		if op.target(p.Target.Revision) != p.Target {
			return false, domain.ErrIdentity
		}
		if op.Released.At != 0 {
			if p.Target.Revision != op.Released.Revision {
				return false, domain.ErrConflict
			}
			recorded = op.Released.At
			return false, nil
		}
		if p.Target.Revision != image.Revision {
			return false, domain.ErrConflict
		}
		row := image.Tasks[p.Target.TaskID]
		if op.Settled || row.Pending != p.Target.OperationID || !row.Task.Releasable(op.Intent.Action, op.Lineage) {
			return false, domain.ErrState
		}
		op.Released = task.Released{
			Revision: p.Target.Revision,
			At:       p.At,
		}
		image.Operations[p.Target.OperationID] = op
		recorded = p.At
		return true, nil
	})
	if err != nil {
		return 0, err
	}
	return recorded, nil
}
