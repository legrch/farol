package log

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// labelsWithin is how long a call waits for the names of the workspaces.
const labelsWithin = 100 * time.Millisecond

// Label asks for the names again and gives the one of a workspace.
func (j *recorder) Label(ctx context.Context, workspaceID string) string {
	j.mu.Lock()
	j.asked++
	question := j.asked
	j.mu.Unlock()
	labels := j.named(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	if labels != nil && question == j.asked && !j.closed {
		j.labels = labels
	}
	return j.labels[workspaceID]
}

// named is nil where the log did not answer in time, which is not the same as no
// workspaces.
func (j *recorder) named(ctx context.Context) map[string]string {
	bounded, stop := j.deps.Deadlines.WithTimeout(ctx, labelsWithin)
	defer stop()
	data, ok := j.ask(bounded, methodLabels, document.New())
	if !ok {
		return nil
	}
	labels := map[string]string{}
	for _, value := range data.List("workspaces") {
		workspace, _ := value.(*document.Object)
		if _, known := labels[workspace.Text("id")]; !known {
			labels[workspace.Text("id")] = workspace.Text("label")
		}
	}
	return labels
}
