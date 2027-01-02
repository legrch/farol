package agent

import (
	"context"
	"errors"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// flight is one preparation, under the facts of the caller that began it, or one
// reach, under none.
type flight struct {
	facts publication.AgentFacts
	// reach says that no publication was asked, so none is asked again.
	reach  bool
	budget time.Duration
	// starts says that this preparation may start the server, and absent that one
	// which may not found none. absent is read only after done.
	starts bool
	absent bool
	done   chan struct{}
	result Prepared
	err    error
}

func (c *Capability) fly(f *flight) {
	ctx, cancel := c.d.Deadlines.WithTimeout(c.life, f.budget)
	f.result, f.err = c.measure(ctx, f)
	cancel()
	// The end of the flight's own context is not an end of any caller's.
	if errors.Is(f.err, context.Canceled) || errors.Is(f.err, context.DeadlineExceeded) {
		f.err = domain.ErrUnavailable
	}
	// In one step, so that whoever finds the slot empty finds the flight finished.
	c.mu.Lock()
	defer c.mu.Unlock()
	if f.reach {
		c.reaching = nil
	} else {
		c.flight = nil
	}
	close(f.done)
}

// measure proves the host twice: the Codex that asks for the server, and then the
// managed program that the server runs, which need not be the same. Without facts
// the Codex that asks is the one a search finds.
func (c *Capability) measure(ctx context.Context, f *flight) (Prepared, error) {
	var none Prepared
	facts := f.facts
	// A reach is for a stop, which asks less of a program than a start does.
	proven := c.d.Hosts.Select
	if f.reach {
		proven = c.d.Hosts.Stopping
	}
	asking, err := proven(ctx, facts.Host)
	if err != nil {
		return none, err
	}
	if !f.reach {
		now, err := c.d.Publication.Facts(ctx)
		if err != nil {
			return none, err
		}
		if now.Refusal() != "" || !unmoved(facts, now) || ctx.Err() != nil {
			return none, domain.ErrUnavailable
		}
	}
	server, err := c.server(ctx, f, clientport.CodexHost{
		Executable: asking.Path,
		SHA256:     asking.SHA256,
		Socket:     codex.ControlSocket(c.d.Home),
		Home:       c.d.Home,
	})
	if err != nil {
		return none, err
	}
	managed := codex.Expected{
		Path:   server.ManagedPath,
		SHA256: server.ManagedDigest,
	}
	program, err := proven(ctx, managed)
	if err != nil {
		return none, err
	}
	// The selector searches where the expected file does not qualify.
	if program.Path != managed.Path || program.SHA256 != managed.SHA256 {
		return none, &domain.CodexFailure{Code: codex.Incompatible}
	}
	return Prepared{
		Program: program,
		Server:  server,
	}, nil
}

// server is the shared server of the flight. One that may not start it and finds
// none is refused as unavailable.
func (c *Capability) server(ctx context.Context, f *flight, host clientport.CodexHost) (codex.Server, error) {
	if f.starts {
		return c.d.Daemon.Ensure(ctx, host)
	}
	server, err := c.d.Daemon.Find(ctx, host)
	if err != nil {
		return codex.Server{}, err
	}
	if server == nil {
		f.absent = true
		return codex.Server{}, &domain.CodexFailure{Code: codex.DaemonUnavailable}
	}
	return *server, nil
}
