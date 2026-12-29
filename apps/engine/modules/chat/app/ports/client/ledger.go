package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Ledger records the one-shot operation of an attachment task. Its failures say
// by their kind whether something may have been written.
type Ledger interface {
	Prepare(ctx context.Context, id string) error
	// Intent permits the one Send only where it answers granted.
	Intent(ctx context.Context, id string) (granted bool, err error)
	Discard(ctx context.Context, id string) error
	// Retain keeps how a permitted Send ended until the owner has it.
	Retain(ctx context.Context, id string, result operation.Result) (operation.Record, error)
}
