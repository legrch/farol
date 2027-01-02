package task

import (
	"context"
	"maps"
	"slices"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ListTasks copies every retained task in the order of the IDs. It reads the image
// once and publishes nothing. While writes are fenced the image may lack the last
// create, so the list is unknown, as a missing ID is to FindOperation and FindTask.
func (j *Filesystem) ListTasks(ctx context.Context) ([]repoport.ProfileTask, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	if j.fenced.Load() {
		return nil, domain.ErrUnknown
	}
	started, seen := map[string]uint64{}, map[string]uint64{}
	for _, op := range image.Operations {
		id := op.Intent.TaskID
		for _, event := range op.Events.Events {
			seen[id] = max(seen[id], event.TimestampMillis)
			if op.Intent.Action == task.Create && event.Sequence == 1 {
				started[id] = event.TimestampMillis
			}
		}
	}
	rows := make([]repoport.ProfileTask, 0, len(image.Tasks))
	for _, id := range slices.Sorted(maps.Keys(image.Tasks)) {
		snapshot := image.Tasks[id]
		op := image.Operations[snapshot.Pending]
		var target task.Release
		if op.Released.At == 0 && snapshot.Task.Releasable(op.Intent.Action, op.Lineage) {
			target = op.target(image.Revision)
		}
		rows = append(rows, repoport.ProfileTask{
			Snapshot:   snapshot,
			Pending:    op.Intent.Action,
			Unstarted:  op.unstarted(),
			Release:    target,
			ReleasedAt: op.waivedAt(),
			Started:    started[id],
			Seen:       seen[id],
			Reported:   image.Operations[snapshot.Task.DispatchID()].Events.Reported(),
		})
	}
	return rows, nil
}
