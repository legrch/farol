package update

import (
	"context"

	rules "github.com/legrch/farol/modules/release/domain/update"
)

// The desktop's side: it takes the effects and answers them by identity.

type NextCommand struct{}

// NextResult is the oldest effect nobody has taken. One with an ID waits for an
// Answer; one without is performed and not answered.
type NextResult struct{ Effect rules.Effect }

// Next waits for one effect for the single consumer. An effect is handed out at
// most once and never again: a consumer that gives up while it waits has taken
// nothing, and one that vanishes afterwards leaves the effect outstanding.
func (s *Service) Next(ctx context.Context, _ NextCommand) (*NextResult, error) {
	s.gate.Lock()
	occupied := s.reading
	s.reading = true
	s.gate.Unlock()
	if occupied {
		return nil, ErrOccupied
	}
	defer func() {
		s.gate.Lock()
		s.reading = false
		s.gate.Unlock()
	}()
	for {
		effect, found, err := s.take(ctx)
		if err != nil {
			return nil, err
		}
		if found {
			s.arm(effect)
			return &NextResult{Effect: effect}, nil
		}
		select {
		case <-s.ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *Service) take(ctx context.Context) (rules.Effect, bool, error) {
	gaveUp := ctx.Err()
	s.gate.Lock()
	defer s.gate.Unlock()
	switch {
	case gaveUp != nil:
		return rules.Effect{}, false, gaveUp
	case s.lost:
		return rules.Effect{}, false, ErrUnavailable
	case len(s.outbox) == 0 && s.drained:
		return rules.Effect{}, false, ErrClosed
	case len(s.outbox) == 0:
		return rules.Effect{}, false, nil
	}
	effect := s.outbox[0]
	s.outbox = s.outbox[1:]
	if held, ok := s.issued[effect.ID]; ok {
		held.taken = true
		s.issued[effect.ID] = held
	}
	return effect, true, nil
}

// AnswerCommand answers one effect the consumer took.
type AnswerCommand struct {
	Effect uint64
	Answer rules.Answer
}

// AnswerResult says whether the answer was accepted. A refused one changed
// nothing and is no error of the update.
type AnswerResult struct{ Rejection rules.Rejection }

// Answer records a fact, so it does not depend on the caller's context. The
// notice bound is this service's own: nobody else may expire an effect.
func (s *Service) Answer(_ context.Context, command AnswerCommand) (*AnswerResult, error) {
	now := s.read()
	s.gate.Lock()
	defer s.gate.Unlock()
	if !s.issued[command.Effect].taken {
		return &AnswerResult{Rejection: rules.NotOutstanding}, nil
	}
	if _, expired := command.Answer.(rules.Expired); expired {
		return &AnswerResult{Rejection: rules.Mismatched}, nil
	}
	return &AnswerResult{Rejection: s.reduce(now, rules.Reply{Effect: command.Effect, Answer: command.Answer})}, nil
}

// ProgressCommand observes a download the consumer took.
type ProgressCommand struct {
	Effect   uint64
	Progress rules.Progress
}
type ProgressResult struct{ Rejection rules.Rejection }

func (s *Service) Progress(_ context.Context, command ProgressCommand) (*ProgressResult, error) {
	now := s.read()
	s.gate.Lock()
	defer s.gate.Unlock()
	if !s.issued[command.Effect].taken {
		return &ProgressResult{Rejection: rules.NotOutstanding}, nil
	}
	return &ProgressResult{Rejection: s.reduce(now, rules.Report{Effect: command.Effect, Progress: command.Progress})}, nil
}
