package agent

import (
	"cmp"
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Reach finds the shared server for the owner's stop of a stored task. It asks no
// publication, approval, folder or model, and never starts a server. Callers that
// ask at once share one search, never that of a preparation. The candidate has
// the binding, the proven managed program of the server and its socket.
func (c *Capability) Reach(ctx context.Context, binding task.Binding) (publication.Candidate, error) {
	var none publication.Candidate
	if !binding.Valid() || binding.Provider != task.Codex || binding.ProfileID != c.d.ProfileID || binding.HostID != c.d.HostID {
		return none, task.ErrIdentity
	}
	// A caller that has left begins and joins nothing.
	if ctx.Err() != nil {
		return none, task.ErrUnavailable
	}
	c.mu.lock()
	if c.life.Err() != nil {
		c.mu.unlock()
		return none, task.ErrUnavailable
	}
	shared := c.reaching
	if shared == nil {
		shared = &flight{reach: true, budget: reachBudget, done: make(chan struct{})}
		c.reaching = shared
		go c.fly(shared)
	}
	c.mu.unlock()
	select {
	case <-shared.done:
	case <-ctx.Done():
		return none, task.ErrUnavailable
	}
	if shared.err != nil {
		return none, shared.err
	}
	program := shared.result.Program.Joined()
	// A stop needs the proof of the interrupt, and no other.
	if witness := program.Interrupt; !witness.Supported() {
		return none, &codex.Failure{Code: cmp.Or(witness.Code, codex.Incompatible), Version: program.Version}
	}
	return publication.Candidate{Binding: binding, Program: program, Socket: shared.result.Server.Socket}, nil
}

// reachBudget bounds one whole search.
const reachBudget = 12 * time.Second
