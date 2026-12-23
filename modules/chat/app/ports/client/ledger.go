package client

import "context"

// Ledger records the one-shot operation of an attachment task. Its failures say
// by their kind whether something may have been written.
type Ledger interface {
	Prepare(ctx context.Context, id string) error
	// Intent permits the one Send only where it answers granted.
	Intent(ctx context.Context, id string) (granted bool, err error)
	Discard(ctx context.Context, id string) error
}
