package task

import (
	"context"
	"maps"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// List copies every retained task in the order of the IDs. It reads the image
// once and publishes nothing. While writes are fenced the image may lack the last
// create, so the list is unknown, as a missing ID is to Lookup and Read.
func (j *Filesystem) List(ctx context.Context) ([]repo.ProfileTask, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	if j.fenced.Load() {
		return nil, task.ErrUnknown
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
	rows := make([]repo.ProfileTask, 0, len(image.Tasks))
	for _, id := range slices.Sorted(maps.Keys(image.Tasks)) {
		snapshot := image.Tasks[id]
		rows = append(rows, repo.ProfileTask{Snapshot: snapshot, Pending: image.Operations[snapshot.Pending].Intent.Action, Started: started[id], Seen: seen[id],
			Reported: reported(image.Operations[snapshot.Task.DispatchID].Events.Events)})
	}
	return rows, nil
}

// reported is the last end among the events of one turn.
func reported(events []task.ExecutionEvent) (ended task.Lifecycle) {
	for _, event := range events {
		if event.Kind == task.ProviderTerminal {
			ended = event.ReportedLifecycle
		}
	}
	return ended
}
