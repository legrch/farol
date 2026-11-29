package port

import (
	"context"

	wf "github.com/legrch/farol/modules/task/domain/workflow"
)

// WorkflowAdmission belongs to the trusted runtime. It rechecks the exact parent
// and serializes global resource reservations at the actual launch boundary. It
// must reject paused/closed parents and enforce capacity across simultaneous
// callers/workflows. A policy budget in Tick alone is not an authority grant.
// Do invokes the callback at most once; errors after invocation stay unknown.
// The runtime retains unknown reservations until supported reconciliation.
type WorkflowAdmission interface {
	Do(context.Context, wf.Parent, string, func() error) error
}
