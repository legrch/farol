package authority

import (
	"context"
	"sync"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
)

// Holds are the reservations the desktop holds by name. Each belongs to the
// connection that took it: only that connection gives it back, and it ends with
// the connection.
type Holds struct {
	mu   sync.Mutex
	held map[string]*hold
}

type hold struct {
	// connection is closed where the connection that took it ends. The transport
	// serves every request of one connection under the same one.
	connection <-chan struct{}
	release    func(service.Released)
	// forget ends the watch over the connection.
	forget func() bool
}

// NewHolds holds nothing.
func NewHolds() *Holds { return &Holds{held: map[string]*hold{}} }

// Keep names a reservation taken for the connection of ctx. Where that ends
// first, an Agent is taken to run: nobody said otherwise.
func (h *Holds) Keep(ctx context.Context, id string, release func(service.Released)) {
	taken := &hold{connection: ctx.Done(), release: release}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.held[id] = taken
	taken.forget = context.AfterFunc(ctx, func() { h.end(id, taken.connection, true) })
}

// Release gives the reservation back. One this connection does not hold is no
// error: it was given back before, or was never its own.
func (h *Holds) Release(ctx context.Context, id string, agentRunning bool) {
	h.end(id, ctx.Done(), agentRunning)
}

func (h *Holds) end(id string, connection <-chan struct{}, agentRunning bool) {
	h.mu.Lock()
	taken := h.held[id]
	if taken == nil || taken.connection != connection {
		h.mu.Unlock()
		return
	}
	delete(h.held, id)
	h.mu.Unlock()
	taken.forget()
	taken.release(service.Released{AgentRunning: agentRunning})
}
