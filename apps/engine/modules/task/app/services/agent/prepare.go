package agent

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type PrepareQuery struct{}

// PrepareResult is the shared server as it was observed and the proof of the
// program that it runs.
type PrepareResult struct {
	Program codex.Probed
	Server  codex.Server
}

// Prepare makes sure that the Codex an agent would work over runs and is proven.
// Callers that ask at once share one preparation, which belongs to the engine: a
// caller that leaves ends only its own waiting. A finished one is not kept.
func (s *Service) Prepare(ctx context.Context, _ PrepareQuery) (*PrepareResult, error) {
	return s.prepare(ctx, true)
}

// prepare is Prepare for a caller that says whether the server may be started. A
// caller that may not shares a preparation that may; one that may does not take
// from a preparation that may not that nothing runs: it begins another.
func (s *Service) prepare(ctx context.Context, starts bool) (*PrepareResult, error) {
	facts, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	var shared *flight
	for shared == nil || shared.absent && starts {
		// A caller that has left begins and joins nothing.
		if ctx.Err() != nil {
			return nil, task.ErrUnavailable
		}
		s.mu.lock()
		if s.life.Err() != nil {
			s.mu.unlock()
			return nil, task.ErrUnavailable
		}
		shared = s.flight
		if shared == nil {
			shared = &flight{facts: facts, starts: starts, done: make(chan struct{})}
			s.flight = shared
			go s.fly(shared)
		}
		s.mu.unlock()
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
	result         PrepareResult
	err            error
}

func (s *Service) fly(f *flight) {
	ctx, cancel := s.d.WithTimeout(s.life, preparationBudget)
	defer cancel()
	f.result, f.err = s.measure(ctx, f)
	// The end of the flight's own context is not an end of any caller's.
	if errors.Is(f.err, context.Canceled) || errors.Is(f.err, context.DeadlineExceeded) {
		f.err = task.ErrUnavailable
	}
	s.mu.lock()
	s.flight = nil
	s.mu.unlock()
	close(f.done)
}

// measure proves the host twice: the Codex that asks for the server, and then the
// managed program that the server runs, which need not be the same.
func (s *Service) measure(ctx context.Context, f *flight) (PrepareResult, error) {
	var none PrepareResult
	facts := f.facts
	asking, err := s.d.Hosts.Select(ctx, facts.Host)
	if err != nil {
		return none, err
	}
	now, err := s.d.Publication.Facts(ctx)
	if err != nil {
		return none, err
	}
	if now.Refusal() != "" || !unmoved(facts, now) || ctx.Err() != nil {
		return none, task.ErrUnavailable
	}
	server, err := s.server(ctx, f, client.CodexHost{Executable: asking.Path, SHA256: asking.SHA256,
		Socket: codex.ControlSocket(s.d.Home), Home: s.d.Home})
	if err != nil {
		return none, err
	}
	managed := codex.Expected{Path: server.ManagedPath, SHA256: server.ManagedDigest}
	program, err := s.d.Hosts.Select(ctx, managed)
	if err != nil {
		return none, err
	}
	// The selector searches where the expected file does not qualify.
	if program.Path != managed.Path || program.SHA256 != managed.SHA256 {
		return none, &codex.Failure{Code: codex.Incompatible}
	}
	return PrepareResult{Program: program, Server: server}, nil
}

// server is the shared server of the flight. One that may not start it and finds
// none is refused as unavailable.
func (s *Service) server(ctx context.Context, f *flight, host client.CodexHost) (codex.Server, error) {
	if f.starts {
		return s.d.Daemon.Ensure(ctx, host)
	}
	server, found, err := s.d.Daemon.Find(ctx, host)
	if err == nil && !found {
		f.absent = true
		return codex.Server{}, &codex.Failure{Code: codex.DaemonUnavailable}
	}
	return server, err
}
