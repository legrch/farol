package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// checks are what one fence of a write asks, in order.
type checks []func() error

func (c checks) all() error {
	for _, check := range c {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

// durable refuses a settlement over a file that moved on: a write whose
// readback failed can leave the held document behind the disk, and a settlement
// must not overwrite that newer revision.
func (s *Capability) durable(expected *document.Object, changed *bool) func() error {
	return func() error {
		saved, err := s.deps.Documents.LoadDocument()
		if err != nil {
			return err
		}
		if saved == nil || !document.Same(s.floored(saved), expected) {
			*changed = true
			return sourceChanged{durable: saved}
		}
		return nil
	}
}

func (s *Capability) release(ctx context.Context, operation string) {
	if lease := s.leases.take(operation); lease != nil {
		lease.Release(context.WithoutCancel(ctx))
	}
}
