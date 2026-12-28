package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Dispatch struct {
	Intent  task.Intent
	Message string
}

type Observation struct {
	Reference task.Reference
	Lifecycle task.Lifecycle
	Result    string
	// Unreadable says that the turn completed and its final text cannot be read
	// within the client's bounds. Result is empty then, and reading again gives
	// the same.
	Unreadable bool
}

// A selected provider never retries or falls back. Supports is selected-host
// capability/model evidence, not a CLI-version inference or permission grant.
// Rejected receipts attest no effect; otherwise report uncertainty.
// DispatchObserved dispatches one turn and records the events of that same
// dispatch and connection. It must finish all progress callbacks before returning.
// Callback failure is binding.
type Provider interface {
	Supports(context.Context, task.Binding) (task.Capabilities, error)
	DispatchObserved(context.Context, Dispatch, func(task.Reference) error, func(context.Context, task.ExecutionEvent) error) (task.Receipt, error)
	Observe(context.Context, task.Binding, task.Reference) (Observation, error)
}
