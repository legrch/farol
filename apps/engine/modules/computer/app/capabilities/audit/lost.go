package audit

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Lost counts rows that never reached the log, and stores every count that is
// still owed: a backend that closes has no later turn for it.
func (c *Capability) Lost(counted audit.Counters) {
	if c.open() != nil {
		return
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	c.owe(counted)
	c.publish()
}
