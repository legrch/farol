package lifetime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// releaseBudget is what the release of the scratch gets, whatever Retire was
// asked under.
const releaseBudget = 2 * time.Second

// Retire ends the lifetime that was opened, if one was, then asks join whether
// every call that used it has returned, and last releases the scratch that was
// opened. An opening that was not plainly refused, and an opening, an end or a
// join that outlasts ctx, leave the outcome unknown, and the scratch in place.
func (c *Capability) Retire(ctx context.Context, join func(context.Context) bool) error {
	err := c.end(ctx)
	if !join(ctx) {
		c.mu.Lock()
		c.undrained = true
		c.mu.Unlock()
		err = errors.Join(domain.ErrUnknown, err)
	}
	if released := c.release(); released != nil {
		err = errors.Join(err, released)
	}
	return err
}

// end takes no further opening and ends what the one opening made.
func (c *Capability) end(ctx context.Context) error {
	c.mu.Lock()
	c.ended = true
	opening := c.opening
	c.mu.Unlock()
	if opening == nil {
		return nil
	}
	if !gate.Wait(ctx, opening) {
		c.mu.Lock()
		// The opener stores and closes under mu, so exactly one of both ends
		// what it got.
		if !gate.Closed(opening) {
			c.abandoned, c.left = true, true
			c.mu.Unlock()
			return domain.ErrUnknown
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	lifetime, failed := c.lifetime, c.err
	c.mu.Unlock()
	var lost error
	if task.Unproved(failed) {
		lost = fmt.Errorf("%w: opening: %w", domain.ErrUnknown, failed)
		c.mu.Lock()
		c.left = true // What it left open was never closed.
		c.mu.Unlock()
	}
	if lifetime == nil {
		return lost
	}
	// The end closes a journal, which takes no context.
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		result <- lifetime.Close(ctx)
		close(done)
	}()
	err := domain.ErrUnknown
	if gate.Wait(ctx, done) {
		err = <-result
	}
	if err != nil {
		c.mu.Lock()
		c.left = true
		c.mu.Unlock()
	}
	if lost != nil {
		return errors.Join(lost, err)
	}
	return err
}

// release closes the scratch that was opened, once, with what is known of its
// users: where a client may run on or a call did not return, the directory stays
// as it is. Nothing opens after the end, so an opening under way is the last
// one, and it is closed also when it outlasts the budget. What finishes past the
// budget is unknown. Every later release tells what the first did.
func (c *Capability) release() error {
	c.mu.Lock()
	scratching, told := c.scratching, c.unreleased
	c.scratching = nil
	c.mu.Unlock()
	if scratching == nil {
		return told
	}
	ctx, cancel := c.deadlines.WithTimeout(context.Background(), releaseBudget)
	defer cancel()
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		<-scratching
		c.mu.Lock()
		joins := repoport.ScratchJoins{
			ClientsExited: !c.left,
			CallsReturned: !c.undrained,
		}
		c.mu.Unlock()
		err := c.directory.CloseScratch(ctx, joins)
		// The clock decides too: a late finish must not pass while the
		// deadline's notification is still on its way.
		if deadline, bounded := ctx.Deadline(); ctx.Err() != nil || bounded && !c.now().Before(deadline) {
			err = errors.Join(domain.ErrUnknown, err)
		}
		result <- err
		close(done)
	}()
	err := domain.ErrUnknown
	if gate.Wait(ctx, done) {
		err = <-result
	}
	c.mu.Lock()
	c.unreleased = err
	c.mu.Unlock()
	return err
}
