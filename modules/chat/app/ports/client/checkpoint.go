package client

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/budget"
)

// CheckpointSource is the original live source one selection reads.
type CheckpointSource interface {
	// Read must return original immutable events under current disclosure authority.
	// Completed-only/text-only catalogues cannot satisfy this complete-source port.
	Read(context.Context, budget.Binding) (budget.Source, error)
	// Check pins the SAME activation, account, model and exact source head. It
	// never re-admits an old lease or derives authority from a SourceRef.
	Check(context.Context, budget.SourceRef) error
}
