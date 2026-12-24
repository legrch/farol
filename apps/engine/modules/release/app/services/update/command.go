package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// run applies one command and waits for its completion with the caller's
// context. A caller that already gave up starts nothing.
func (s *Service) run(ctx context.Context, command rules.Command) (rules.Completion, error) {
	if err := ctx.Err(); err != nil {
		return rules.Completion{}, err
	}
	call, done, err := s.start(command)
	if err != nil {
		return rules.Completion{}, err
	}
	return s.await(ctx, call, done)
}

// start applies one command and returns where its completion arrives. A running
// Close or normal Quit is joined instead of applied again, so callers that give
// up leave nothing in the state. Close ends the lifetime, so it is served after
// the channel was lost as well.
func (s *Service) start(command rules.Command) (uint64, chan rules.Completion, error) {
	now := s.read()
	done := make(chan rules.Completion, 1)
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.lost && command.Kind != rules.Close {
		return 0, nil, ErrUnavailable
	}
	shared := joinable(command)
	if call, running := s.running[command.Kind]; shared && running {
		s.wait(call, done)
		return call, done, nil
	}
	s.calls++
	command.Call = s.calls
	s.wait(command.Call, done)
	if shared {
		s.running[command.Kind] = command.Call
	}
	s.reduce(now, command)
	return command.Call, done, nil
}

// joinable is whether a later caller gets the same answer as the first one:
// every Close, and every normal Quit whose request the rules take.
func joinable(command rules.Command) bool {
	return command.Kind == rules.Close || command.Kind == rules.ApplyOnQuit && command.Request.Admissible()
}

// wait registers one caller of a call. The caller holds the gate.
func (s *Service) wait(call uint64, done chan rules.Completion) {
	if s.waiters[call] == nil {
		s.waiters[call] = map[chan rules.Completion]struct{}{}
	}
	s.waiters[call][done] = struct{}{}
}

// await gives up without cancelling the operation: only the completion is
// dropped. The caller then holds its own context error, never a result or a
// refusal, and reads what happened from Status.
func (s *Service) await(ctx context.Context, call uint64, done chan rules.Completion) (rules.Completion, error) {
	select {
	case completion := <-done:
		return completion, failure(completion)
	case <-ctx.Done():
	}
	s.gate.Lock()
	delete(s.waiters[call], done)
	if len(s.waiters[call]) == 0 {
		delete(s.waiters, call)
	}
	s.gate.Unlock()
	// A completion that arrived together with the cancellation says more.
	select {
	case completion := <-done:
		return completion, failure(completion)
	default:
		return rules.Completion{}, ctx.Err()
	}
}

// failure is the error of a failed completion. Only Close gives a code, that of
// an abandoned write.
func failure(completion rules.Completion) error {
	switch {
	case !completion.Failed:
		return nil
	case completion.Code != "":
		return ErrUnconfirmed
	default:
		return ErrFailed
	}
}
