package lifecycle

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Closed is the uninterrupted member and tool exclusion for one command.
// It checks what Inherit would require without starting a successor or
// acknowledging a Stop. The desktop's own drain receipt is still required.
type Closed struct{ state *closedState }

type closedState struct {
	origin   context.Context
	owner    *Service
	lifetime repo.CheckedLifetime
	drain    capability.ExecutionDrain
	failed   bool
}

// HoldClosed claims the MCP lifetime and then takes the execution drain under
// it. It owns both from their acquisition: a failure at any step releases what was
// taken, in reverse order. take is lent the claim, and its drain is this owner's.
func HoldClosed[L repo.CheckedLifetime](ctx context.Context, files repo.ClosedLifecycle[L],
	take func(lifetime L, current func() error) (capability.ExecutionDrain, error)) (*Closed, error) {
	if files == nil || take == nil {
		return nil, domain.ErrMember
	}
	lifetime, err := files.ClaimClosed(ctx)
	if err != nil {
		return nil, err
	}
	s := &closedState{origin: ctx, owner: &Service{files: files}, lifetime: lifetime}
	current := func() error { return s.current(ctx) }
	if err := current(); err != nil {
		return nil, errors.Join(err, lifetime.Release())
	}
	drain, err := take(lifetime, current)
	if err != nil || drain == nil {
		return nil, errors.Join(domain.ErrMember, err, lifetime.Release())
	}
	s.drain = drain
	held := &Closed{state: s}
	if err := held.Check(ctx); err != nil {
		return nil, errors.Join(err, held.Close())
	}
	return held, nil
}

func (s *closedState) current(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || s.origin.Err() != nil || s.lifetime == nil {
		return domain.ErrMember
	}
	for _, step := range []func() error{s.lifetime.Check, s.owner.settled, s.owner.marked, s.owner.inactive, s.owner.clean, s.lifetime.Check, s.origin.Err, ctx.Err} {
		if err := step(); err != nil {
			return domain.Refused(err)
		}
	}
	return nil
}

// Check runs synchronously under the same owner's two exclusions.
func (c *Closed) Check(ctx context.Context) error {
	if c == nil || c.state == nil || c.state.failed || c.state.drain == nil {
		return domain.ErrMember
	}
	s := c.state
	s.failed = true
	if err := s.current(ctx); err != nil {
		return err
	}
	if err := s.drain.Check(ctx); err != nil {
		return err
	}
	if err := s.current(ctx); err != nil {
		return err
	}
	s.failed = false
	return nil
}

func (c *Closed) Close() error {
	if c == nil || c.state == nil || c.state.drain == nil {
		return domain.ErrMember
	}
	s := c.state
	// Even a successful last observation may have preceded a replacement
	// of the Stop or a new maintenance claim. Always release both locks.
	last := c.Check(s.origin)
	d, l := s.drain, s.lifetime
	s.drain, s.lifetime = nil, nil
	return errors.Join(last, d.Close(), l.Release())
}
