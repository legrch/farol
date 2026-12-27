package fence

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Closed is borrowed synchronously for one offline update. The original
// exclusions stay in place even after an unsuccessful observation.
type Closed struct {
	state *closedState
}

type closedState struct {
	service *Service
	lock    *Hold
	files   repo.CheckedFence
	records repo.RetiredMutations
	failed  bool
}

// DrainClosed takes the same exclusions as a live drain. Only the existing
// execution fence and the retired records are needed, never a fresh start.
func DrainClosed(ctx context.Context, files repo.CheckedFence, records repo.RetiredMutations, now func() time.Time) (*Closed, error) {
	if ctx == nil || ctx.Err() != nil || files == nil || records == nil || now == nil {
		return nil, domain.ErrUnread
	}
	service := New(files, now)
	held, err := service.Drain(ctx, DrainCommand{})
	if err != nil {
		return nil, err
	}
	c := &Closed{state: &closedState{service: service, lock: held.Lock, files: files, records: records}}
	if err := c.Check(ctx); err != nil {
		return nil, errors.Join(err, c.Close())
	}
	return c, nil
}

// Check re-reads both generations of Computer work under the original
// exclusions. Losing the evidence ends this admission, including all copies.
func (c *Closed) Check(ctx context.Context) error {
	if c == nil || c.state == nil || c.state.lock == nil || c.state.failed {
		return domain.ErrLock
	}
	s := c.state
	s.failed = true
	if ctx == nil || ctx.Err() != nil {
		return domain.ErrUnread
	}
	if err := s.files.Check(); err != nil {
		return err
	}
	settled, err := s.records.Settled(ctx)
	if err != nil {
		return domain.ErrRecords
	}
	if !settled {
		return domain.ErrUnsettled
	}
	if err := s.service.admit(); err != nil {
		return err
	}
	if err := errors.Join(s.files.Check(), ctx.Err()); err != nil {
		return err
	}
	s.failed = false
	return nil
}

// Close never retries a failed release.
func (c *Closed) Close() error {
	if c == nil || c.state == nil || c.state.lock == nil {
		return domain.ErrLock
	}
	lock := c.state.lock
	c.state.lock = nil
	if err := lock.Release(); err != nil {
		return errors.Join(domain.ErrRelease, err)
	}
	return nil
}
