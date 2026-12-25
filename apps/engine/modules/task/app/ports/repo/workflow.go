package repo

import (
	"context"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// WorkflowStore is the concrete Task filesystem that takes part in global
// admission. Implementations are comparable handles of that exact object, never
// of its path or an ID.
type WorkflowStore interface {
	Plan(context.Context, string) (wf.Plan, error)
	Lookup(context.Context, string) (*Operation, error)
}

// WorkflowStores reports the journal's store at the time of the call, or false
// when the journal cannot take part.
type WorkflowStores func() (WorkflowStore, bool)
