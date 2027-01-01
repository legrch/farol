// Package agent says which projects an agent may work in now, and what the reading
// of its stored work stands on, over the Codex that runs for this account. It
// grants nothing and starts no task.
package agent

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// Deps are a Capability's ports and names. WithTimeout is the context
// function of that name, injected because this layer may not reach it.
type Deps struct {
	Publication             capability.AgentPublication
	Hosts                   capability.CodexSelector
	Daemon                  client.CodexDaemon
	Connections             client.CodexConnections
	Folders                 client.CodexFolders
	Models                  capability.AgentModel
	ProfileID, HostID, Home string
	WithTimeout             func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Capability shares one preparation of the agent's Codex among its callers, and
// beside it one reach.
type Capability struct {
	d Deps
	// life ends with Close, and the flight with it.
	life context.Context
	end  context.CancelFunc
	// mu guards the flights and is never held during IO.
	mu               gate
	flight, reaching *flight
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// New is inert. A launch without an agent profile or host refuses each request.
// lifetime is the engine's: a preparation ends with it.
func New(lifetime context.Context, d Deps) *Capability {
	if lifetime == nil || d.Publication == nil || d.Hosts == nil || d.Daemon == nil || d.Connections == nil || d.Folders == nil ||
		d.Models == nil || d.ProfileID == "" || d.HostID == "" || d.Home == "" || d.WithTimeout == nil {
		return &Capability{}
	}
	life, end := context.WithCancel(lifetime)
	return &Capability{d: d, life: life, end: end, mu: make(gate, 1)}
}

// The handoff asks the capability itself for what stored work stands on.
var _ capability.AgentWork = (*Capability)(nil)

// The handoff lists and starts over its projects.
var _ capability.AgentProjects = (*Capability)(nil)

// And for the server that a stop of a stored task is sent to.
var _ capability.AgentReach = (*Capability)(nil)

// current reads what the publication says to agents now. Facts that refuse agent
// work are that refusal, and nothing is read once the capability is closed.
func (c *Capability) current(ctx context.Context) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	if c.life == nil || c.life.Err() != nil {
		return none, domain.ErrUnavailable
	}
	facts, err := c.d.Publication.Facts(ctx)
	if err != nil {
		return none, err
	}
	switch facts.Refusal() {
	case "":
		return facts, nil
	case domain.ErrFullAccess.Error():
		return none, domain.ErrFullAccess
	case domain.ErrAgentWorkspace.Error():
		return none, domain.ErrAgentWorkspace
	}
	return none, domain.ErrUnavailable
}

// unmoved reports facts of the same host under the same approval.
func unmoved(start, now publication.AgentFacts) bool {
	return now.Host == start.Host && now.HostGeneration == start.HostGeneration && now.Grant.Generation == start.Grant.Generation
}

// prepare is Prepare for a caller that says whether the server may be started. A
// caller that may not shares a preparation that may; one that may does not take
// from a preparation that may not that nothing runs: it begins another.
func (c *Capability) prepare(ctx context.Context, starts bool) (*Prepared, error) {
	facts, err := c.current(ctx)
	if err != nil {
		return nil, err
	}
	var shared *flight
	for shared == nil || shared.absent && starts {
		// A caller that has left begins and joins nothing.
		if ctx.Err() != nil {
			return nil, domain.ErrUnavailable
		}
		c.mu.lock()
		if c.life.Err() != nil {
			c.mu.unlock()
			return nil, domain.ErrUnavailable
		}
		shared = c.flight
		if shared == nil {
			shared = &flight{facts: facts, starts: starts, budget: preparationBudget, done: make(chan struct{})}
			c.flight = shared
			go c.fly(shared)
		}
		c.mu.unlock()
		select {
		case <-shared.done:
		case <-ctx.Done():
			select {
			case <-shared.done:
			default:
				return nil, &domain.CodexFailure{Code: codex.AgentPreparing}
			}
		}
	}
	if !unmoved(shared.facts, facts) {
		return nil, domain.ErrUnavailable
	}
	if shared.err != nil {
		return nil, shared.err
	}
	result := shared.result
	return &result, nil
}

// preparationBudget bounds one whole preparation.
const preparationBudget = 40 * time.Second
