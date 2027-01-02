package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Snapshot is the state of the owner there is now. A caller that waited may not
// bring the one it saw before: its older state would get the newer number.
func (c *Capability) Snapshot() tunnel.Snapshot {
	c.snapshots.Lock()
	defer c.snapshots.Unlock()
	c.revision++
	// The count first: a state read after a Stop must not carry an older one.
	c.mutex.Lock()
	state, owner := tunnel.Snapshot{
		Stops:    c.stops,
		Revision: c.revision,
	}, c.owner
	c.mutex.Unlock()
	if owner != nil {
		state.State = owner.State()
	}
	return state
}
