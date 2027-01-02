package publication

import (
	"context"
	"errors"
	"sync"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// AgentGrants grants an agent work on a project it may work in, and the reading
// of stored work. It reads the publication and measures; it has no way to find,
// start or ask a Codex. It is used by pointer: the grants share one window.
type AgentGrants struct {
	Agents Agents
	HostID string
	// Home is the home of the Codex that works for an agent.
	Home    string
	Scratch func(context.Context) (repoport.Scratch, error)
	// Verifier makes the check of one sealed authority.
	Verifier func() selectionclient.SelectionVerifier
	Now      func() time.Time
	// Retained remembers what was granted for the owner's stop. Nil remembers
	// nothing.
	Retained *Retained

	mu     sync.Mutex
	window window
}

var _ capabilityport.AgentGrants = (*AgentGrants)(nil)

// facts reads what the publication of the origin says to agents, for a binding
// of its profile and of this host.
func (g *AgentGrants) facts(ctx context.Context, origin codex.ProfileOrigin, binding task.Binding) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	facts, err := g.Agents.Facts(ctx)
	if err != nil {
		return none, err
	}
	if g.Agents.Publication.Origin() != origin || binding.Provider != task.Codex || binding.ProfileID != origin.ProfileID || binding.HostID != g.HostID {
		return none, domain.ErrIdentity
	}
	return facts, nil
}

// from is where the window of a new grant begins. A grant keeps it.
func (g *AgentGrants) from() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.window.start(g.Now())
}

// classified keeps the refusals a caller can act on and says of anything else
// that there is no grant.
func classified(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{domain.ErrFullAccess, domain.ErrAgentWorkspace, domain.ErrIdentity} {
		if errors.Is(err, known) {
			return known
		}
	}
	return domain.ErrUnavailable
}
