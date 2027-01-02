package task

import (
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (image *filesystemImage) reusesLaunch(i task.Intent, ref task.Reference) bool {
	for _, op := range image.Operations {
		if op.Settled && i.ReusesLaunch(ref, op.Intent, op.Receipt) {
			return true
		}
	}
	return false
}

// filesystemSettle ends a pending operation with its receipt and leaves the task
// as next. The revision is the caller's to raise, once for its whole update.
func filesystemSettle(image *filesystemImage, id string, receipt task.Receipt, next task.Task) error {
	op, snapshot, err := filesystemPending(image, id)
	if err != nil {
		return err
	}
	op.Lineage, err = receipt.Settlement(op.Intent, op.Lineage)
	if err != nil {
		return err
	}
	if receipt.State == task.Known && image.reusesLaunch(op.Intent, receipt.Reference) {
		return domain.ErrIdentity
	}
	if err := task.Pending(snapshot.Task, op.Intent).CheckNext(receipt, next); err != nil {
		return err
	}
	op.Receipt, op.Settled = receipt, true
	snapshot.Task, snapshot.Pending = next, ""
	image.Operations[id], image.Tasks[next.ID()] = op, snapshot
	return nil
}

// filesystemReplace gives up on the pending message or stop of a task for a stop
// that takes its place. One that the provider acknowledged is known, not given up.
func filesystemReplace(image *filesystemImage, before repoport.Snapshot, id string) error {
	if before.Pending != id {
		return domain.ErrConflict
	}
	if action := image.Operations[id].Intent.Action; action != task.Message && action != task.Cancel {
		return domain.ErrUnknown
	}
	return filesystemSettle(image, id, task.Receipt{
		State: task.Rejected,
		Code:  task.NeverKnown,
	}, before.Task)
}
