package task

import (
	"context"
	"maps"
	"slices"

	"github.com/legrch/farol/modules/task/app/ports/repo"
)

// List copies every retained task in the order of the IDs. It reads the image
// once and publishes nothing. While writes are fenced the image may be older
// than the last publication, as for Lookup and Read.
func (j *Filesystem) List(ctx context.Context) ([]repo.ProfileTask, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	image, err := j.load(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]repo.ProfileTask, 0, len(image.Tasks))
	for _, id := range slices.Sorted(maps.Keys(image.Tasks)) {
		snapshot := image.Tasks[id]
		rows = append(rows, repo.ProfileTask{Snapshot: snapshot, Pending: image.Operations[snapshot.Pending].Intent.Action})
	}
	return rows, nil
}
