package policy

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Task owns what a saved document means to it. These ask it in process what the
// desktop used to ask over the wire.

// Tasks compares what two documents give running Tasks.
type Tasks struct {
	Compare func(ctx context.Context, before, after []byte) (bool, error)
}

var _ peer.DocumentTasks = Tasks{}

// Changed reports that the second document gives running Tasks something else.
func (t Tasks) Changed(ctx context.Context, before, after *document.Object) (bool, error) {
	return t.Compare(ctx, document.Compact(settings.TaskFacts(before)), document.Compact(settings.TaskFacts(after)))
}

// Models resolves the saved Task model policy.
type Models struct {
	Resolve func(ctx context.Context, config, selection []byte) (bool, error)
}

var _ peer.DocumentModels = Models{}

// Ready reports that the policy resolves a model for a Codex Task.
func (m Models) Ready(ctx context.Context, _ uint64, tasks any) bool {
	ready, err := m.Resolve(ctx, document.Compact(tasks), []byte(`{"harness":"codex"}`))
	return err == nil && ready
}
