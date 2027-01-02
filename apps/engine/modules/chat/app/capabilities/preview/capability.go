// Package preview holds the one preview of the read-only ChatGPT task, and
// reserves it for one command at a time.
package preview

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// Capability holds the read-only preview of one running core.
type Capability struct {
	// gate guards the fields below. It is never held over a port, so that a Send
	// that waits for the page holds nobody up.
	gate owner.Gate
	held *capabilityport.Preview
	// busy: a command that asks a port is under way.
	busy bool
}

// New holds no preview. The gate is dedicated to it.
func New(gate owner.Gate) *Capability {
	return &Capability{gate: gate}
}

var _ capabilityport.Previews = (*Capability)(nil)
