package store

import (
	"context"
)

// StagedMutableWorkspace is a private Scratch-only execution port. BeginStage
// retains the process exclusion gate but performs no native effect. The caller
// owns exactly one Execute and must Release only after terminal persistence.
// Existing journal records never enter this port.
type StagedMutableWorkspace interface {
	BeginStage(context.Context, MutationRequest) (StagedMutation, error)
}

// StagedMutation keeps its gate through Execute, the caller's terminal Save,
// and Release. Execute joins the native descriptor close and its post-check.
// Release is an idempotent synchronous in-memory gate release, not a native effect.
type StagedMutation interface {
	Execute(context.Context) (*MutationReceipt, error)
	Release()
}
