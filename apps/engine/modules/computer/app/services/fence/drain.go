package fence

import (
	"context"
	"errors"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

type DrainCommand struct{}

// DrainResult holds every Computer tool and every raise out until the lock is
// released.
type DrainResult struct{ Lock *Hold }

// Drain takes the fence alone for work that replaces the product. It waits for
// no effect: busy or unreadable is refused, and only a call that reads is ended
// for it.
func (s *Service) Drain(ctx context.Context, _ DrainCommand) (*DrainResult, error) {
	mutation, err := s.files.Mutation(ctx, 0)
	if err != nil {
		return nil, domain.Refused(err)
	}
	// Said before the fence is taken, so that nobody it refuses reads another
	// reason.
	s.drains(true)
	lock, err := s.exclusive(ctx, domain.ErrDraining)
	if err != nil {
		s.drains(false)
		return nil, errors.Join(err, mutation.Release())
	}
	release := func() error {
		err := lock.Release()
		s.drains(false)
		return errors.Join(err, mutation.Release())
	}
	if err := s.admit(); err != nil {
		return nil, errors.Join(err, release())
	}
	return &DrainResult{Lock: &Hold{release: release}}, nil
}

// Hold is both exclusions of a drain.
type Hold struct{ release func() error }

func (h *Hold) Release() error { return h.release() }
