package port

import (
	"context"

	wf "github.com/legrch/farol/modules/task/domain/workflow"
)

// WorkflowComposer supplies transient input, separately from content-free plan
// identity. Only dependency outputs already accepted by the workflow service are
// exposed.
type WorkflowComposer interface {
	Compose(context.Context, wf.Step, map[string]string) (WorkflowSelection, string, error)
}
