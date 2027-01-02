package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Guard is the host guard of one connector slot: the negative authority its
// Close revokes and the currentness every effect of its participant owner is
// joined to. Its own Gate is taken before F and R.
type Guard struct {
	gate        Gate
	root        capabilityport.Publications
	lifetime    context.Context
	host        connector.Host
	publication identity.Publication
	fence       uint64
	closed      bool // guarded by gate
}

// NewGuard binds one slot's guard to this root: gate is the slot's own,
// lifetime the backend's, and host, publication and fence are exactly what the
// slot's Open selected.
func NewGuard(root capabilityport.Publications, gate Gate, lifetime context.Context, host connector.Host, record identity.Publication, fence uint64) *Guard {
	return &Guard{
		gate:        gate,
		root:        root,
		lifetime:    lifetime,
		host:        host,
		publication: record,
		fence:       fence,
	}
}

// Unavailable gives the guard the same refusal as the root before it takes any gate.
func (s *Capability) Unavailable() error {
	return workspace.Unavailable()
}

// WithConnectorCurrent runs inspect once with whether the slot is current,
// holding the guard's gate, then F, then R. The fence's active bit is not
// part of it. inspect takes none of those gates again. It performs no IO but
// the bounded final publications capability.CurrentConnectorGuard names; a renewal's
// check reads the record under the gates already held.
func (g *Guard) WithConnectorCurrent(ctx context.Context, params capabilityport.WithConnectorCurrentParams) error {
	host := params.Host
	inspect := params.Inspect

	if ctx == nil || inspect == nil {
		return g.root.Unavailable()
	}
	g.gate.Lock()
	defer g.gate.Unlock()
	return g.root.WithCurrent(context.Background(), func(held publication.Current) error {
		current := host.Client.Valid() && !g.closed && ctx.Err() == nil && g.lifetime.Err() == nil && host == g.host &&
			!held.Unknown && !held.Exhausted && !held.Withdrawing && held.Revision == g.fence &&
			held.Known != nil && held.Known.Publication == g.publication
		return inspect(current)
	})
}

// Close makes every later check report the slot not current. It waits for a
// check in progress, performs no IO and is safe to repeat.
func (g *Guard) Close() {
	g.gate.Lock()
	g.closed = true
	g.gate.Unlock()
}

// Joins reports that the guard is bound to root.
func (g *Guard) Joins(root capabilityport.Publications) bool {
	return g.root == root
}
