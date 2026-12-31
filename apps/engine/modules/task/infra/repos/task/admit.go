package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// filesystemFolderBusy refuses a second worker in a folder where one of the two is
// a handed off task, which has no parent. No Chat turn waits for such a task, and
// nobody else sees what a Chat started meanwhile: the folder is looked at in the
// same update that stores the intent. Two tasks of Chats may share a folder.
func filesystemFolderBusy(image *filesystemImage, i task.Intent) bool {
	if i.Admission == (task.AdmissionBinding{}) {
		return false
	}
	chat := i.Parent != (task.Parent{})
	for id, other := range image.Tasks {
		if chat && other.Task.Parent != (task.Parent{}) {
			continue
		}
		if id != i.TaskID && other.Task.Occupies(i.Binding.Writer, other.Pending, image.Operations[other.Pending].waivedAt() != 0) {
			return true
		}
	}
	return false
}
func (j *Filesystem) Admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task) (*repo.Admission, error) {
	return j.admit(ctx, i, revision, prepared, "")
}
func (j *Filesystem) AdmitStop(ctx context.Context, i task.Intent, revision uint64, prepared task.Task, replaced string) (*repo.Admission, error) {
	if i.Action != task.Cancel || !task.ID(replaced) {
		return nil, domain.ErrInvalid
	}
	return j.admit(ctx, i, revision, prepared, replaced)
}
func (j *Filesystem) admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task, replaced string) (*repo.Admission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	if op, found := image.Operations[i.OperationID]; found {
		if op.Intent != i {
			return nil, domain.ErrConflict
		}
		return &repo.Admission{Operation: op.operation(), Snapshot: image.Tasks[i.TaskID]}, nil
	}
	var admitted *repo.Admission
	size, operations := filesystemBounds(i.Action)
	err = j.updateWithin(ctx, size, func(image *filesystemImage) (bool, error) {
		if !filesystemIntent(i) || prepared.ID != i.TaskID || prepared.Binding != i.Binding || prepared.Parent != i.Parent || prepared.Admission.Binding != i.Admission {
			return false, domain.ErrInvalid
		}
		if op, found := image.Operations[i.OperationID]; found {
			if op.Intent != i {
				return false, domain.ErrConflict
			}
			admitted = &repo.Admission{Operation: op.operation(), Snapshot: image.Tasks[i.TaskID]}
			return false, nil
		}
		if len(image.Operations) >= operations {
			return false, domain.ErrFull
		}
		before, found := image.Tasks[i.TaskID]
		if before.Revision != revision {
			return false, domain.ErrConflict
		}
		if replaced != "" {
			if err := filesystemReplace(image, before, replaced); err != nil {
				return false, err
			}
			before = image.Tasks[i.TaskID]
		}
		if before.Pending != "" {
			return false, domain.ErrUnknown
		}
		if i.Action == task.Create {
			if found {
				return false, domain.ErrConflict
			}
			if filesystemFolderBusy(image, i) {
				return false, domain.ErrBusy
			}
			if len(image.Tasks) >= filesystemMaxTasks {
				return false, domain.ErrFull
			}
			if revision != 0 || prepared.Reference != (task.Reference{}) || prepared.Lifecycle != task.Unknown || prepared.Result != "" || prepared.DispatchID != "" || prepared.CancelRequested || prepared.DeliveryDispatchID != "" || !filesystemAdmission(prepared.Admission, i.TaskID) || (i.Admission != (task.AdmissionBinding{}) && prepared.Admission.State != task.AdmissionActive) {
				return false, domain.ErrInvalid
			}
		} else {
			if !found {
				return false, domain.ErrNotFound
			}
			// The next turn of a Chat's Claude task is a resume; a handed off one has none.
			next := i.Action == task.Continue || i.Action == task.Resume && i.Parent != (task.Parent{})
			if next && filesystemFolderBusy(image, i) {
				return false, domain.ErrBusy
			}
			if err := filesystemPrepare(image, before.Task, prepared, i); err != nil {
				return false, err
			}
		}
		if before.Revision == ^uint64(0) {
			return false, domain.ErrUnavailable
		}
		op := repo.Operation{Intent: i, Receipt: task.Receipt{State: task.Uncertain}}
		before.Task, before.Pending = prepared, i.OperationID
		before.Revision++
		image.Tasks[i.TaskID], image.Operations[i.OperationID] = before, filesystemStored(op)
		admitted = &repo.Admission{Operation: op, Snapshot: before, Claimed: true}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return admitted, nil
}
