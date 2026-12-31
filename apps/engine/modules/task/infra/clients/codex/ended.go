package codex

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Ended is the last turn whose end this client was told.
func (c *Client) Ended() task.Reference {
	c.eventMu.Lock()
	defer c.eventMu.Unlock()
	return c.ended
}
