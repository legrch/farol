package continuity

import "github.com/legrch/farol/apps/engine/modules/chat/domain/session"

// Concluded answers what the recovery concluded of the fence, without waiting
// for a recovery under way. It answers false while nothing is concluded.
func (c *Capability) Concluded() (session.Fence, bool) {
	if c == nil {
		return session.Fence{}, false
	}
	select {
	case <-c.concluded:
		return c.fence, true
	default:
		return session.Fence{}, false
	}
}
