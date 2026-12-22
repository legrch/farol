package update

import (
	"context"

	rules "github.com/legrch/farol/modules/release/domain/update"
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

// start applies one command and returns where its completion arrives. Close ends
// the lifetime, so it is served after the channel was lost as well.
func (s *Service) start(command rules.Command) (uint64, <-chan rules.Completion, error) {
	now := s.read()
	done := make(chan rules.Completion, 1)
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.lost && command.Kind != rules.Close {
		return 0, nil, ErrUnavailable
	}
	s.calls++
	command.Call = s.calls
	s.waiters[command.Call] = done
	s.reduce(now, command)
	return command.Call, done, nil
}

// await gives up without cancelling the operation: only the completion is
// dropped. The caller then holds its own context error, never a result or a
// refusal, and reads what happened from Status.
func (s *Service) await(ctx context.Context, call uint64, done <-chan rules.Completion) (rules.Completion, error) {
	select {
	case completion := <-done:
		return completion, failure(completion)
	case <-ctx.Done():
	}
	s.gate.Lock()
	delete(s.waiters, call)
	s.gate.Unlock()
	// A completion that arrived together with the cancellation says more.
	select {
	case completion := <-done:
		return completion, failure(completion)
	default:
		return rules.Completion{}, ctx.Err()
	}
}

// failure is the error of a failed completion. Only Close gives a code, the
// unconfirmed notice write.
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
