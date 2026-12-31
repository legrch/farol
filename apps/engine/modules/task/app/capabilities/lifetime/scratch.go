package lifetime

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Scratch is the directory the clients of this lifetime work in: it is opened
// once, for an original opening asks an empty directory and clients may be
// working in it by the next call. Retire releases it.
func (c *Capability) Scratch(ctx context.Context) (store.Scratch, error) {
	c.mu.lock()
	if c.ended {
		c.mu.unlock()
		return store.Scratch{}, task.ErrUnavailable
	}
	scratching := c.scratching
	first := scratching == nil
	if first {
		scratching = make(chan struct{})
		c.scratching = scratching
	}
	c.mu.unlock()
	if first {
		// The directory outlives the call that happened to open it.
		root, err := c.directory.Open(context.WithoutCancel(ctx))
		c.mu.lock()
		c.scratch, c.missing = root, err
		close(scratching)
		c.mu.unlock()
	} else if !await(ctx, scratching) {
		return store.Scratch{}, task.ErrUnavailable
	}
	c.mu.lock()
	defer c.mu.unlock()
	return c.scratch, c.missing
}
