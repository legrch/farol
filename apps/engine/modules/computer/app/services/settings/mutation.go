package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// superseding gives the next revision to a change that changes nothing.
func superseding(change settings.Change) settings.Change {
	return func(before *document.Object) (*document.Object, error) {
		next, err := change(before)
		if err == nil && next == before {
			next = before.With("revision", before.Count("revision")+1)
		}
		return next, err
	}
}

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
func (s *Service) durable(expected *document.Object, changed *bool) func() error {
	return func() error {
		saved, err := s.deps.Documents.Load()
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

// code is the refusal of a rule as the desktop knows it.
func code(err error) string {
	var choice settings.Refusal
	var record connector.Refusal
	switch {
	case errors.As(err, &choice) && refusals[string(choice)]:
		return string(choice)
	case errors.As(err, &record) && refusals[string(record)]:
		return string(record)
	}
	return codeUnavailable
}

func (s *Service) hold(operation string, lease peer.DocumentLease) {
	s.mu.lock()
	defer s.mu.unlock()
	s.leases[operation] = lease
}

func (s *Service) release(ctx context.Context, operation string) {
	s.mu.lock()
	lease, ok := s.leases[operation]
	delete(s.leases, operation)
	s.mu.unlock()
	if ok {
		lease.Release(context.WithoutCancel(ctx))
	}
}
