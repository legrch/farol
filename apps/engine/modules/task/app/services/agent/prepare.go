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
	facts, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.lock()
	if s.life.Err() != nil {
		s.mu.unlock()
		return nil, task.ErrUnavailable
	}
	shared := s.flight
	if shared == nil {
		shared = &flight{facts: facts, done: make(chan struct{})}
		s.flight = shared
		go s.fly(shared)
	}
	s.mu.unlock()
	select {
	case <-shared.done:
	case <-ctx.Done():
		return nil, &codex.Failure{Code: codex.AgentPreparing}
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
	facts  publication.AgentFacts
	done   chan struct{}
	result PrepareResult
	err    error
}

func (s *Service) fly(f *flight) {
	ctx, cancel := s.d.WithTimeout(s.life, preparationBudget)
	defer cancel()
	f.result, f.err = s.measure(ctx, f.facts)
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
func (s *Service) measure(ctx context.Context, facts publication.AgentFacts) (PrepareResult, error) {
	var none PrepareResult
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
	server, err := s.d.Daemon.Ensure(ctx, client.CodexHost{Executable: asking.Path, SHA256: asking.SHA256,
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
