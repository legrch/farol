package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// An admission runs Receive, Admit, Begin and Start, in that order. The adapter
// does its own work between them: it prepares the context and the prompt after
// Receive, opens the host's response after Admit and admits the task's page
// after Begin.

type ReceiveCommand struct{ Request turn.Request }

type ReceiveResult struct {
	Turn turn.ID
	// Round names the new turn's first response.
	Round turn.RoundID
	// Continuation: the request continues Turn, and Output takes it.
	Continuation bool
}

// Receive routes a request of the host. A new one holds its thread and a slot
// until Admit or Abandon.
func (s *Service) Receive(_ context.Context, cmd ReceiveCommand) (*ReceiveResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	next, receipt := s.route.Receive(cmd.Request)
	s.route = next
	if receipt.Code != "" {
		return nil, receipt.Code
	}
	if !receipt.Continuation {
		s.turns[receipt.Turn] = &held{thread: cmd.Request.Thread, key: cmd.Request.Key, round: receipt.Round}
	}
	return &ReceiveResult{Turn: receipt.Turn, Round: receipt.Round, Continuation: receipt.Continuation}, nil
}

type AbandonCommand struct{ Turn turn.ID }

type AbandonResult struct{}

// Abandon drops a held request the adapter refused before Admit. Once the record
// is asked for, only the record's answer may end the reservation.
func (s *Service) Abandon(_ context.Context, cmd AbandonCommand) (*AbandonResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if s.at(cmd.Turn, reserved) == nil {
		return nil, turn.TurnState
	}
	next, code := s.route.Abandon(cmd.Turn)
	s.route = next
	if code != "" {
		return nil, code
	}
	delete(s.turns, cmd.Turn)
	return &AbandonResult{}, nil
}

type AdmitCommand struct {
	Turn turn.ID
	// Intent is the digest of what this turn asks, which its record keeps.
	Intent string
}

type AdmitResult struct{}

// Admit writes the durable record of a held request. Success means the host's
// turn exists and its lifetime runs. A record that was refused, unwritten or
// unproven refuses the turn, and no such turn is ever granted a Send. A record
// that may be left of a refused turn makes the refusal unproven.
func (s *Service) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	s.parts.Gate.Lock()
	kept := s.at(cmd.Turn, reserved)
	if kept == nil {
		s.parts.Gate.Unlock()
		return nil, turn.TurnState
	}
	kept.stage = recording
	key := kept.key
	s.parts.Gate.Unlock()

	answer := record(s.parts.Records.Admit(ctx, key, cmd.Intent))
	now := s.parts.Clock.Now()

	s.parts.Gate.Lock()
	next, step := s.route.Admit(cmd.Turn, answer, now)
	s.route = next
	if step.Code == "" {
		kept.stage = admitted
	} else {
		delete(s.turns, cmd.Turn)
	}
	s.parts.Gate.Unlock()

	// A record that may exist, or that could not be removed again.
	unproven := answer == turn.RecordUnknown
	if step.Release {
		unproven = !s.release(ctx, key)
	}
	if step.Code != "" {
		return nil, declined(step.Code, unproven)
	}
	// The admission and its deadline are published before the alarm is armed,
	// so that whatever the alarm finds is this turn.
	s.watch(cmd.Turn, kept, now.Add(turn.Lifetime))
	return &AdmitResult{}, nil
}

// record maps the store's closed answer; anything it does not name is unproven.
func record(answer repo.TurnAdmission) turn.Record {
	switch answer {
	case repo.TurnAdmitted:
		return turn.RecordAdmitted
	case repo.TurnReplayed:
		return turn.RecordReplayed
	case repo.TurnConflict:
		return turn.RecordConflict
	case repo.TurnUnavailable:
		return turn.RecordUnavailable
	}
	return turn.RecordUnknown
}
