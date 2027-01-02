package task

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/profile"
)

// Unfinished reports a task no Chat turn started that is not seen at its end: one
// with an operation pending, or running, or of a lifecycle nobody saw. It takes
// no lease and makes nothing, so it is good only for what no harm comes of when
// it is wrong: a journal that is not there or cannot be read holds none.
func Unfinished(root profile.Root) bool {
	selected := selectedRoot(root)
	bytes, err := peekImage(selected)
	if err != nil {
		return false
	}
	image, err := filesystemDecode(bytes)
	return err == nil && image.ProfileID == selected.ProfileID && image.unfinished()
}

// unfinished reports a task of the handoff that is not seen at its end.
func (i *filesystemImage) unfinished() bool {
	for _, s := range i.Tasks {
		if handedOff(s.Task) && (s.Pending != "" || s.Task.Lifecycle() == task.Running || s.Task.Lifecycle() == task.Unknown) {
			return true
		}
	}
	return false
}

// handedOff reports a task that no Chat turn started.
func handedOff(t task.Task) bool {
	return t.Parent() == (task.Parent{}) && t.Admission() != (task.ExecutionAdmission{})
}

func (j *Filesystem) FindOperation(ctx context.Context, id string) (*repoport.OperationRecord, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !task.ID(id) {
		return nil, domain.ErrInvalid
	}
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	op, found := image.Operations[id]
	if !found {
		if j.fenced.Load() {
			return nil, domain.ErrUnknown
		}
		return nil, nil
	}
	out := op.operation()
	return &out, nil
}
func (j *Filesystem) FindTask(ctx context.Context, id string) (*repoport.Snapshot, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !task.ID(id) {
		return nil, domain.ErrInvalid
	}
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	snapshot, found := image.Tasks[id]
	if !found {
		if j.fenced.Load() {
			return nil, domain.ErrUnknown
		}
		return nil, nil
	}
	return &snapshot, nil
}
