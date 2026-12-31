// Package agent says which projects an agent may work in now, and what the reading
// of its stored work stands on, over the Codex that runs for this account. It
// grants nothing and starts no task.
package agent

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Dependencies are a Capability's ports and names. WithTimeout is the context
// function of that name, injected because this layer may not reach it.
type Dependencies struct {
	Publication             capability.AgentPublication
	Hosts                   capability.CodexSelector
	Daemon                  client.CodexDaemon
	Connections             client.CodexConnections
	Folders                 client.CodexFolders
	Models                  capability.AgentModel
	ProfileID, HostID, Home string
	WithTimeout             func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Capability shares one preparation of the agent's Codex among its callers.
type Capability struct {
	d Dependencies
	// life ends with Close, and the flight with it.
	life context.Context
	end  context.CancelFunc
	// mu guards flight and is never held during IO.
	mu     gate
	flight *flight
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// New is inert. lifetime is the engine's: a preparation ends with it.
func New(lifetime context.Context, d Dependencies) (*Capability, error) {
	if lifetime == nil || d.Publication == nil || d.Hosts == nil || d.Daemon == nil || d.Connections == nil || d.Folders == nil ||
		d.Models == nil || d.ProfileID == "" || d.HostID == "" || d.Home == "" || d.WithTimeout == nil {
		return nil, task.ErrUnavailable
	}
	life, end := context.WithCancel(lifetime)
	return &Capability{d: d, life: life, end: end, mu: make(gate, 1)}, nil
}

// The handoff asks the capability itself for what stored work stands on.
var _ capability.AgentWork = (*Capability)(nil)

// current reads what the publication says to agents now. Facts that refuse agent
// work are that refusal, and nothing is read once the capability is closed.
func (c *Capability) current(ctx context.Context) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	if c.life.Err() != nil {
		return none, task.ErrUnavailable
	}
	facts, err := c.d.Publication.Facts(ctx)
	if err != nil {
		return none, err
	}
	switch facts.Refusal() {
	case "":
		return facts, nil
	case task.ErrFullAccess.Error():
		return none, task.ErrFullAccess
	case task.ErrAgentWorkspace.Error():
		return none, task.ErrAgentWorkspace
	}
	return none, task.ErrUnavailable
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
			return nil, task.ErrUnavailable
		}
		c.mu.lock()
		if c.life.Err() != nil {
			c.mu.unlock()
			return nil, task.ErrUnavailable
		}
		shared = c.flight
		if shared == nil {
			shared = &flight{facts: facts, starts: starts, done: make(chan struct{})}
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
				return nil, &codex.Failure{Code: codex.AgentPreparing}
			}
		}
	}
	if !unmoved(shared.facts, facts) {
		return nil, task.ErrUnavailable
	}
	if shared.err != nil {
		return nil, shared.err
	}
	result := shared.result
	return &result, nil
}

// preparationBudget bounds one whole preparation.
const preparationBudget = 40 * time.Second

// flight is one preparation, under the facts of the caller that began it.
type flight struct {
	facts publication.AgentFacts
	// starts says that this preparation may start the server, and absent that one
	// which may not found none. absent is read only after done.
	starts, absent bool
	done           chan struct{}
	result         Prepared
	err            error
}

func (c *Capability) fly(f *flight) {
	ctx, cancel := c.d.WithTimeout(c.life, preparationBudget)
	defer cancel()
	f.result, f.err = c.measure(ctx, f)
	// The end of the flight's own context is not an end of any caller's.
	if errors.Is(f.err, context.Canceled) || errors.Is(f.err, context.DeadlineExceeded) {
		f.err = task.ErrUnavailable
	}
	c.mu.lock()
	c.flight = nil
	c.mu.unlock()
	close(f.done)
}

// measure proves the host twice: the Codex that asks for the server, and then the
// managed program that the server runs, which need not be the same.
func (c *Capability) measure(ctx context.Context, f *flight) (Prepared, error) {
	var none Prepared
	facts := f.facts
	asking, err := c.d.Hosts.Select(ctx, facts.Host)
	if err != nil {
		return none, err
	}
	now, err := c.d.Publication.Facts(ctx)
	if err != nil {
		return none, err
	}
	if now.Refusal() != "" || !unmoved(facts, now) || ctx.Err() != nil {
		return none, task.ErrUnavailable
	}
	server, err := c.server(ctx, f, client.CodexHost{Executable: asking.Path, SHA256: asking.SHA256,
		Socket: codex.ControlSocket(c.d.Home), Home: c.d.Home})
	if err != nil {
		return none, err
	}
	managed := codex.Expected{Path: server.ManagedPath, SHA256: server.ManagedDigest}
	program, err := c.d.Hosts.Select(ctx, managed)
	if err != nil {
		return none, err
	}
	// The selector searches where the expected file does not qualify.
	if program.Path != managed.Path || program.SHA256 != managed.SHA256 {
		return none, &codex.Failure{Code: codex.Incompatible}
	}
	return Prepared{Program: program, Server: server}, nil
}

// server is the shared server of the flight. One that may not start it and finds
// none is refused as unavailable.
func (c *Capability) server(ctx context.Context, f *flight, host client.CodexHost) (codex.Server, error) {
	if f.starts {
		return c.d.Daemon.Ensure(ctx, host)
	}
	server, found, err := c.d.Daemon.Find(ctx, host)
	if err == nil && !found {
		f.absent = true
		return codex.Server{}, &codex.Failure{Code: codex.DaemonUnavailable}
	}
	return server, err
}
