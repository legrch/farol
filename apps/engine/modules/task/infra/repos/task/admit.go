package task

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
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
		if chat && other.Task.Parent() != (task.Parent{}) {
			continue
		}
		if id != i.TaskID && other.Task.Occupies(i.Binding.Writer, other.Pending, image.Operations[other.Pending].waivedAt() != 0) {
			return true
		}
	}
	return false
}
func (j *Filesystem) AdmitTask(ctx context.Context, p repoport.AdmitTaskParams) (*repoport.Admission, error) {
	return j.admit(ctx, p.Intent, p.Revision, p.Prepared, "")
}
func (j *Filesystem) AdmitStop(ctx context.Context, p repoport.AdmitStopParams) (*repoport.Admission, error) {
	if p.Intent.Action != task.Cancel || !task.ID(p.Replaced) {
		return nil, domain.ErrInvalid
	}
	return j.admit(ctx, p.Intent, p.Revision, p.Prepared, p.Replaced)
}
func (j *Filesystem) admit(ctx context.Context, i task.Intent, revision uint64, prepared task.Task, replaced string) (*repoport.Admission, error) {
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
		return &repoport.Admission{
			Operation: op.operation(),
			Snapshot:  image.Tasks[i.TaskID],
		}, nil
	}
	var admitted *repoport.Admission
	size, operations := filesystemBounds(i.Action)
	err = j.updateWithin(ctx, size, func(image *filesystemImage) (bool, error) {
		if !i.Valid() || !i.Matches(prepared) {
			return false, domain.ErrInvalid
		}
		if op, found := image.Operations[i.OperationID]; found {
			if op.Intent != i {
				return false, domain.ErrConflict
			}
			admitted = &repoport.Admission{
				Operation: op.operation(),
				Snapshot:  image.Tasks[i.TaskID],
			}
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
			if revision != 0 {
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
		}
		if err := before.Task.CheckPrepared(i, prepared); err != nil {
			return false, err
		}
		if i.Action == task.Deliver {
			for _, op := range image.Operations {
				if op.Intent.TaskID == i.TaskID && op.Intent.Action == task.Deliver && op.Intent.Expected == i.Expected {
					return false, domain.ErrState
				}
			}
		}
		if before.Revision == ^uint64(0) {
			return false, domain.ErrUnavailable
		}
		op := repoport.OperationRecord{
			Intent:  i,
			Receipt: task.Receipt{State: task.Uncertain},
		}
		before.Task, before.Pending = prepared, i.OperationID
		before.Revision++
		image.Tasks[i.TaskID], image.Operations[i.OperationID] = before, filesystemStored(op)
		admitted = &repoport.Admission{
			Operation: op,
			Snapshot:  before,
			Claimed:   true,
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return admitted, nil
}
