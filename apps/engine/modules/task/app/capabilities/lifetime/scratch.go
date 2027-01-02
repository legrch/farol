package lifetime

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Scratch is the directory the clients of this lifetime work in: it is opened
// once, for an original opening asks an empty directory and clients may be
// working in it by the next call. Retire releases it.
func (c *Capability) Scratch(ctx context.Context) (repoport.Scratch, error) {
	c.mu.Lock()
	if c.ended {
		c.mu.Unlock()
		return repoport.Scratch{}, domain.ErrUnavailable
	}
	scratching := c.scratching
	first := scratching == nil
	if first {
		scratching = make(chan struct{})
		c.scratching = scratching
	}
	c.mu.Unlock()
	if first {
		// The directory outlives the call that happened to open it.
		root, err := c.directory.OpenScratch(context.WithoutCancel(ctx))
		c.mu.Lock()
		c.scratch, c.missing = root, err
		close(scratching)
		c.mu.Unlock()
	} else if !gate.Wait(ctx, scratching) {
		return repoport.Scratch{}, domain.ErrUnavailable
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.scratch, c.missing
}
