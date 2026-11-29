package port

import (
	"context"

	wf "github.com/legrch/farol/modules/task/domain/workflow"
)

// WorkflowEngine runs finite rounds over one immutable plan. Runtime owns the
// per-plan admission, so it receives engines through a WorkflowEngines factory
// and never imports the service that implements them.
type WorkflowEngine interface {
	Tick(context.Context, wf.Plan, wf.Budget, WorkflowMode) (WorkflowReport, error)
	Cancel(context.Context, wf.Plan) (WorkflowReport, error)
	Deliver(context.Context, wf.Plan) (WorkflowReport, error)
}

// WorkflowEngines builds an engine over the consumer-selected Task, composer
// and admission ports.
type WorkflowEngines func(WorkflowTasks, WorkflowComposer, WorkflowAdmission) (WorkflowEngine, error)
