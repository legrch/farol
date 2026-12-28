package update

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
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
			if !s.offer(effect) {
				continue
			}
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

// Next is that of the opened updater. The desktop asks beside its open, so it
// waits for the open until ctx ends. One that is there is seen even when ctx has
// ended as well.
func (l *Lifetime) Next(ctx context.Context, command NextCommand) (*NextResult, error) {
	select {
	case <-l.opened:
	case <-ctx.Done():
	}
	service, err := l.Opened()
	if err != nil {
		return nil, err
	}
	return service.Next(ctx, command)
}

// take hands out the oldest effect that still may leave. The hand-out is an input
// of its own, so it reads the clock and asks the rules under the same gate.
func (s *Service) take(ctx context.Context) (rules.Effect, bool, error) {
	gaveUp := ctx.Err()
	now := s.read()
	s.gate.Lock()
	defer s.gate.Unlock()
	switch {
	case gaveUp != nil:
		return rules.Effect{}, false, gaveUp
	case s.lost:
		return rules.Effect{}, false, ErrUnavailable
	}
	for len(s.outbox) > 0 {
		effect := s.outbox[0]
		s.outbox = s.outbox[1:]
		if effect.ID != 0 {
			// Consent may have changed while it waited.
			s.reduce(now, rules.Leaving{Effect: effect.ID})
			held, outstanding := s.issued[effect.ID]
			if !outstanding {
				continue
			}
			held.taken = true
			s.issued[effect.ID] = held
		}
		return effect, true, nil
	}
	if s.drained {
		return rules.Effect{}, false, ErrClosed
	}
	return rules.Effect{}, false, nil
}

// offer lets the consumer have a taken effect, which it can answer from here on, or
// reports that it does not get it. An installation whose helper the launcher could
// not keep now is blocked instead: the desktop would let its pages and the connector
// go before it asks for the helper, so it does not hear of the installation at all.
func (s *Service) offer(effect rules.Effect) bool {
	if effect.ID == 0 {
		return true
	}
	kept, now := s.kept(effect.Kind), rules.Clock{}
	if !kept {
		now = s.read()
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	held, outstanding := s.issued[effect.ID]
	if !outstanding {
		// The channel was lost meanwhile, which the next look finds.
		return false
	}
	if !kept {
		s.reduce(now, rules.Reply{Effect: effect.ID, Answer: rules.Handoff{Status: rules.Blocked, Code: helperUnkept}})
		return false
	}
	held.offered = true
	s.issued[effect.ID] = held
	return true
}

// kept reports whether an effect of this kind has the helper it needs, if any.
func (s *Service) kept(kind rules.EffectKind) bool {
	return kind != rules.Apply && kind != rules.ApplyQuitting || s.keeper != nil && s.keeper.Available()
}

// AnswerCommand answers one effect the consumer took. Kind is what the consumer
// took it for, and Answer is nil when what it said is no answer of that kind.
type AnswerCommand struct {
	Effect uint64
	Kind   rules.EffectKind
	Answer rules.Answer
}

// AnswerResult says whether the answer was accepted. A refused one changed
// nothing and is no error of the update.
type AnswerResult struct{ Rejection rules.Rejection }

// Answer records a fact, so it does not depend on the caller's context. Only
// this service abandons an effect, at its bound or with the channel.
func (s *Service) Answer(_ context.Context, command AnswerCommand) (*AnswerResult, error) {
	now := s.read()
	s.gate.Lock()
	defer s.gate.Unlock()
	held := s.issued[command.Effect]
	if !held.offered {
		return &AnswerResult{Rejection: rules.NotOutstanding}, nil
	}
	// The effect stays outstanding and can still be answered.
	if _, expired := command.Answer.(rules.Expired); expired || command.Answer == nil || held.kind != command.Kind {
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
	if !s.issued[command.Effect].offered {
		return &ProgressResult{Rejection: rules.NotOutstanding}, nil
	}
	return &ProgressResult{Rejection: s.reduce(now, rules.Report{Effect: command.Effect, Progress: command.Progress})}, nil
}
