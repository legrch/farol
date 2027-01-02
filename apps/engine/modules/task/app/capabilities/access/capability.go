// Package access says what a party of the handoff may be told and change now:
// over a live route, over the grant of a stored row's own binding, and over the
// one that may ask Codex about it.
package access

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Deps are the ports of one profile lifetime. Origin is that lifetime's.
type Deps struct {
	Origin codex.ProfileOrigin
	// Work and Agents give the grant of a stored task by its own journal row.
	Work   capabilityport.AgentWork
	Agents capabilityport.AgentGrants
	Clock  clock.Clock
}

type Capability struct {
	d Deps
}

func New(d Deps) (*Capability, error) {
	if d.Origin == (codex.ProfileOrigin{}) || d.Work == nil || d.Agents == nil || d.Clock == nil {
		return nil, domain.ErrUnavailable
	}
	return &Capability{d: d}, nil
}

// live reports a whole grant of this lifetime that may see and has not expired.
func (c *Capability) live(grant *capabilityport.HandoffGrant) bool {
	return grant != nil && grant.Selection != nil && grant.Authority != nil && grant.Origin == c.d.Origin && grant.See && c.d.Clock.Now().Before(grant.ExpiresAt)
}
