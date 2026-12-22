package registry

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/registry"
)

// change is one transition of the state and what it needs to be made.
type change struct {
	// leased holds the promotion lease from before the save to after it.
	leased bool
	// drained: the change is still taken after Drain.
	drained    bool
	transition func(registry.Registry) (registry.Registry, error)
	// committed runs, if given, once the next state is the state, before another
	// change can see it.
	committed func()
}

// admitted refuses a change before it takes or creates anything. The gate is
// held.
func (s *Service) admitted(c change) error {
	switch {
	case !s.opened, s.fenced:
		return ErrUnavailable
	case s.draining && !c.drained:
		return ErrDraining
	}
	return nil
}

// apply makes one change: the next state from the domain, then the save, and
// only then the state. It answers with the state the change left.
func (s *Service) apply(ctx context.Context, c change) (registry.Registry, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	var none registry.Registry
	if err := s.admitted(c); err != nil {
		return none, err
	}
	var hold client.Hold
	if c.leased {
		held, busy, err := s.parts.Lease.Acquire(ctx)
		if err != nil {
			return none, ErrUnavailable
		}
		if busy {
			return none, ErrExcluded
		}
		defer s.release(held)
		hold = held
	}
	next, err := c.transition(s.state)
	if err != nil {
		return none, err
	}
	// A transition that leaves the file as it is has nothing to save.
	if stored := next.Stored(); !same(stored, s.state.Stored()) {
		if err := s.write(ctx, stored, hold); err != nil {
			return none, err
		}
	}
	s.state = next
	if c.committed != nil {
		c.committed()
	}
	return next, nil
}

// release gives the lease up. A failure here comes after the save was answered,
// so it cannot change that answer.
func (s *Service) release(hold client.Hold) {
	if err := hold.Release(); err != nil {
		s.parts.Log.Println("live task lease release failed")
	}
}

// write makes the file hold next. It returns nil only when that is proven, and
// ErrUnconfirmed only after fencing the service. The gate is held, and hold is
// nil for a change that takes no lease.
func (s *Service) write(ctx context.Context, next registry.Stored, hold client.Hold) error {
	err := s.parts.Repository.Save(ctx, next, s.parts.Clock.Now(), hold)
	switch {
	case err == nil:
	case errors.Is(err, repo.ErrRegistryUnsaved) && !errors.Is(err, repo.ErrRegistryUnknown):
		if errors.Is(err, client.ErrLeaseLost) {
			return ErrExcluded
		}
		return ErrUnavailable
	default:
		// A caller that gave up does not make the file less readable.
		if err := s.confirm(context.WithoutCancel(ctx), next); err != nil {
			return err
		}
	}
	s.stored = &next
	return nil
}

// confirm reads the file once after a save of unknown outcome. Only the new or
// the old state settles it: anything else fences the service.
func (s *Service) confirm(ctx context.Context, next registry.Stored) error {
	got, found, err := s.parts.Repository.Load(ctx)
	if err == nil {
		switch {
		case found && same(got, next):
			return nil
		case !found && s.stored == nil, found && s.stored != nil && same(got, *s.stored):
			return ErrUnavailable
		}
	}
	s.fenced = true
	return ErrUnconfirmed
}

func same(a, b registry.Stored) bool {
	return a.Revision == b.Revision && slices.Equal(a.Tasks, b.Tasks)
}
