package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
)

// InferenceLedger is an extension point for the existing owning journal, not a new store.
// Reserve must atomically consume an operation before any provider IO; uncertain
// reservation/settlement is sticky. No implementation is silently supplied here.
type InferenceLedger interface {
	Reserve(context.Context, inference.Binding, string) (bool, error)
	Settle(context.Context, inference.Binding, inference.Outcome) error
}
