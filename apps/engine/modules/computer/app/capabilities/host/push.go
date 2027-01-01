package host

import "github.com/legrch/farol/apps/engine/modules/computer/domain/host"

// Push takes the desktop's part as it now is. Counter orders the pushes of one
// desktop. The answer says whether the push was taken: one that is not newer
// than the newest changes nothing.
func (c *Capability) Push(counter uint64, snapshot host.Snapshot) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pushed && counter <= c.counter {
		return false
	}
	c.pushed, c.counter = true, counter
	c.held = snapshot
	c.held.Resources = snapshot.Resources.Clone()
	c.quit = c.quit || snapshot.Quit
	return true
}
