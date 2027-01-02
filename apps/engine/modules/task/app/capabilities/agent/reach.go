package agent

import (
	"cmp"
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Reach finds the shared server for the owner's stop of a stored task. It asks no
// publication, approval, folder or model, and never starts a server. Callers that
// ask at once share one search, never that of a preparation. The candidate has
// the binding, the proven managed program of the server, its socket and the
// identity of the server that the program was proven for.
func (c *Capability) Reach(ctx context.Context, binding task.Binding) (publication.Candidate, error) {
	var none publication.Candidate
	if c.life == nil {
		return none, domain.ErrUnavailable
	}
	if !binding.Valid() || binding.Provider != task.Codex || binding.ProfileID != c.d.ProfileID || binding.HostID != c.d.HostID {
		return none, domain.ErrIdentity
	}
	// A caller that has left begins and joins nothing.
	if ctx.Err() != nil {
		return none, domain.ErrUnavailable
	}
	c.mu.Lock()
	if c.life.Err() != nil {
		c.mu.Unlock()
		return none, domain.ErrUnavailable
	}
	shared := c.reaching
	if shared == nil {
		shared = &flight{
			reach:  true,
			budget: reachBudget,
			done:   make(chan struct{}),
		}
		c.reaching = shared
		go c.fly(shared)
	}
	c.mu.Unlock()
	select {
	case <-shared.done:
	case <-ctx.Done():
		return none, domain.ErrUnavailable
	}
	if shared.err != nil {
		return none, shared.err
	}
	program := shared.result.Program.Joined()
	// The interrupt stands only over the handoff, so this asks for both.
	if witness := program.Interrupt; !witness.Supported() {
		return none, &domain.CodexFailure{
			Code:    cmp.Or(witness.Code, codex.Incompatible),
			Version: program.Version,
		}
	}
	return publication.Candidate{
		Binding: binding,
		Program: program,
		Socket:  shared.result.Server.Socket,
		Server:  shared.result.Server.ServerIdentity,
	}, nil
}

// reachBudget bounds one whole search.
const reachBudget = 12 * time.Second
