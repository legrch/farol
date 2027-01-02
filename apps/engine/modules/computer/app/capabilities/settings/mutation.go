package settings

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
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

func (s *Capability) hold(operation string, lease peerport.DocumentLease) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leases[operation] = lease
}

func (s *Capability) release(ctx context.Context, operation string) {
	s.mu.Lock()
	lease, ok := s.leases[operation]
	delete(s.leases, operation)
	s.mu.Unlock()
	if ok {
		lease.Release(context.WithoutCancel(ctx))
	}
}
