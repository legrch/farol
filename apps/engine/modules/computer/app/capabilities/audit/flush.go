package audit

import (
	"context"
)

// Flush stores what is left of a writer. Every append is on disk when it is
// answered, so there is nothing else to wait for than the gate.
func (c *Capability) Flush(ctx context.Context, writer string, counters []byte) (saved bool, err error) {
	if err := c.open(); err != nil {
		return false, err
	}
	if err := ready(ctx); err != nil {
		return false, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	// Both are tried: the writer's counts and the log's own, which may be owed.
	kept := c.keep(writer, counters)
	published := c.publish()
	return kept && published, nil
}
