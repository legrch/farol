package lifetime

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// lateBudget is what the end of a lifetime gets that arrived after Retire.
const lateBudget = 9 * time.Second

// Open answers the lifetime, opening it on the first call. A failed opening is
// not tried again, and nothing opens after Retire. A lifetime answered beside an
// error is still retired.
func (c *Capability) Open() (capabilityport.Profile, error) {
	c.mu.Lock()
	opening, ended := c.opening, c.ended
	first := opening == nil && !ended
	if first {
		opening = make(chan struct{})
		c.opening = opening
	}
	c.mu.Unlock()
	switch {
	case first:
		c.original(opening)
	case !ended:
		<-opening
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return nil, domain.ErrUnavailable
	}
	return c.lifetime, c.err
}

// original is the one opening. One that Retire no longer waits for ends what it
// got: nobody else can.
func (c *Capability) original(opening chan struct{}) {
	lifetime, err := c.opener.Open()
	c.mu.Lock()
	c.lifetime, c.err = lifetime, err
	close(opening)
	abandoned := c.abandoned
	c.mu.Unlock()
	if abandoned && lifetime != nil {
		ctx, cancel := c.deadlines.WithTimeout(context.Background(), lateBudget)
		defer cancel()
		_ = lifetime.Close(ctx) // Retire already told that it may run on.
	}
}
