package route

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

type BeginCommand struct{ Turn turn.ID }

type BeginResult struct {
	// Epoch numbers the page turn; Admission is the registry's name of the
	// thread's task.
	Epoch     uint64
	Admission string
}

// Begin makes the turn the current one of its thread, numbers it and marks its
// task running, all before the first effect of the turn on a page. A registry
// that refuses, or does not prove the begin, refuses the turn; an unproven one
// is also asked to settle that epoch, since the task may be marked running.
func (s *Service) Begin(ctx context.Context, cmd BeginCommand) (*BeginResult, error) {
	s.parts.Gate.Lock()
	kept := s.at(cmd.Turn, admitted)
	if kept == nil {
		s.parts.Gate.Unlock()
		return nil, turn.TurnState
	}
	next, step := s.route.Claim(cmd.Turn)
	s.route = next
	if step.Code != "" {
		alarm := s.drop(cmd.Turn)
		s.parts.Gate.Unlock()
		s.stop(alarm)
		if step.Release {
			s.release(ctx, kept.key)
		}
		return nil, step.Code
	}
	next, step = s.route.Advance(cmd.Turn)
	s.route = next
	if step.Code != "" {
		settlement, alarm := s.refuse(cmd.Turn, step.Code)
		s.parts.Gate.Unlock()
		s.stop(alarm)
		if settlement.Release {
			s.release(ctx, kept.key)
		}
		return nil, step.Code
	}
	kept.stage, kept.epoch = beginning, step.Epoch
	thread, epoch := kept.thread, step.Epoch
	write := s.slot(thread)
	s.parts.Gate.Unlock()

	var answer peer.TaskBegun
	write.run(func() { answer = s.parts.Tasks.Begin(context.WithoutCancel(ctx), thread, epoch) })

	// Only this call ends a beginning turn: a lost, expired or closed host
	// leaves it claimed, for Start or Refuse.
	s.parts.Gate.Lock()
	if answer.Answer.Outcome == peer.TaskDone {
		kept.stage, kept.task = begun, answer.Admission
		s.parts.Gate.Unlock()
		return &BeginResult{Epoch: epoch, Admission: answer.Admission}, nil
	}
	code, unproven := refusal(answer.Answer)
	settlement, alarm := s.refuse(cmd.Turn, code)
	var settle *slot
	if unproven && answer.Admission != "" {
		settle = s.slot(thread)
	}
	s.parts.Gate.Unlock()

	s.stop(alarm)
	if settlement.Release {
		s.release(ctx, kept.key)
	}
	if unproven {
		s.parts.Log.Println("route task begin was not proven")
	}
	if settle != nil {
		// Nothing was sent, so the task is left idle.
		settle.run(func() {
			s.settleTask(ctx, peer.TaskTurn{Thread: thread, Admission: answer.Admission, Epoch: epoch}, turn.TaskIdle)
		})
	}
	return nil, code
}

// refusal is the word the host reads for an answer that is not done, and whether
// the registry may have written.
func refusal(answer peer.TaskAnswer) (turn.Code, bool) {
	code, unproven := turn.TurnState, answer.Outcome != peer.TaskRefused
	if unproven {
		code = turn.StateUnknown
	}
	if answer.Code != "" {
		code = answer.Code
	}
	return code, unproven
}
