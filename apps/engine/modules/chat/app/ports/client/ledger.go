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

// Attempts records the one-shot operation of a check, each in a journal of its
// own. Its failures say by their kind whether something may have been written.
type Attempts interface {
	// Shared reads the ordinary task journal, independent of check history.
	Shared(context.Context) (operation.Record, bool, error)
	Prepare(ctx context.Context, id string) error
	// Intent permits the one Send only where it answers granted.
	Intent(ctx context.Context, id string) (granted bool, err error)
	// Retain keeps how the check ended until the owner has it. Of one that is not
	// intended it is known that nothing was sent.
	Retain(ctx context.Context, id string, intended bool, result operation.Result) (operation.Record, error)
}
