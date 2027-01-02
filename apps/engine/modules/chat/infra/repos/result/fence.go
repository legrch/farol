package result

import (
	"context"
)

// FenceResults attempts a durable UNKNOWN marker once, even after known publication or
// cancellation. A failed attempt stays sticky in this owner; it is never retried.
func (n *Repo) FenceResults(ctx context.Context) error {
	if n == nil || nilContext(ctx) {
		return Invalid
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.disk == nil || n.closed {
		return resultFailure(Unknown, true)
	}
	if !n.poisoned {
		n.poisoned = true
		n.fenceErr = n.disk.poison()
	}
	return n.fenceErr
}
