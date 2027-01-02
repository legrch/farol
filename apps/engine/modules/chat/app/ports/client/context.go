package client

import "context"

// ContextIDs names a new checkpoint.
type ContextIDs interface {
	Checkpoint() (string, error)
}

// FencedSummary is a summary that may still be running on its page.
type FencedSummary struct {
	OperationID string
	TaskID      string
}

// ContextFences is the Computer connector's execution fence: no ordinary tool
// runs while one is raised. A start reconciles it: after Reconcile exactly the
// named summaries are fenced.
type ContextFences interface {
	Raise(context.Context, RaiseParams) error
	Lower(ctx context.Context, operationID string) error
	Reconcile(context.Context, []FencedSummary) error
	// Release takes down every fence of a task that is gone.
	Release(ctx context.Context, taskID string) error
	// Standing says whether any fence record stands.
	Standing(ctx context.Context) (bool, error)
}

type RaiseParams struct {
	OperationID string
	TaskID      string
}
