package host

import "github.com/legrch/farol/apps/engine/modules/computer/domain/host"

// Enter records one task or edit under the desktop's operation ID. The same
// operation asked again is the same entry, whatever was closed or drained
// since: its first answer may be lost.
func (c *Capability) Enter(operation string, kind host.Kind) host.Admission {
	c.mu.lock()
	defer c.mu.unlock()
	if held, entered := c.entries[operation]; entered {
		if held != kind {
			return host.Conflict
		}
		return host.Recorded
	}
	switch {
	case c.closed():
		return host.Closed
	case c.quiet > 0:
		return host.Busy
	}
	c.entries[operation] = kind
	return host.Recorded
}
