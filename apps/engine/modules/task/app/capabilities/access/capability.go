// Package access says what a party of the handoff may be told and change now:
// over a live route, over the grant of a stored row's own binding, and over the
// one that may ask Codex about it.
package access

import (
	"github.com/legrch/farol/apps/engine/kernel/app/port/clock"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Dependencies are the ports of one profile lifetime. Origin is that lifetime's.
type Dependencies struct {
	Origin codexdomain.ProfileOrigin
	// Work and Agents give the grant of a stored task by its own journal row.
	Work   capability.AgentWork
	Agents capability.AgentGrants
	Clock  clock.Clock
}

type Capability struct{ d Dependencies }

func New(d Dependencies) (*Capability, error) {
	if d.Origin == (codexdomain.ProfileOrigin{}) || d.Work == nil || d.Agents == nil || d.Clock == nil {
		return nil, task.ErrUnavailable
	}
	return &Capability{d: d}, nil
}

// live reports a whole grant of this lifetime that may see and has not expired.
func (c *Capability) live(grant *capability.HandoffGrant) bool {
	return grant != nil && grant.Selection != nil && grant.Authority != nil && grant.Origin == c.d.Origin && grant.See && c.d.Clock.Now().Before(grant.ExpiresAt)
}
