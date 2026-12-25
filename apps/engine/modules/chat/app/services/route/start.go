package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type StartCommand struct{ Turn turn.ID }

type StartResult struct{ Epoch uint64 }

// Start records that the task admitted the turn and launches it in the registry.
// No Send is granted until the registry proved the launch. One it did not prove
// ends the turn here, as a page run that submitted nothing; the refusal is
// unproven when the launch or what ended the turn may be stored.
func (s *Service) Start(ctx context.Context, cmd StartCommand) (*StartResult, error) {
	s.parts.Gate.Lock()
	kept := s.at(cmd.Turn, begun)
	if kept == nil {
		s.parts.Gate.Unlock()
		return nil, turn.TurnState
	}
	next, step := s.route.Start(cmd.Turn)
	s.route = next
	if step.Code != "" {
		s.parts.Gate.Unlock()
		return nil, step.Code
	}
	kept.stage = launching
	task := peer.TaskTurn{Thread: kept.thread, Admission: kept.task, Epoch: step.Epoch}
	write := s.slot(kept.thread)
	s.parts.Gate.Unlock()

	answer := behind
	write.run(func() {
		if s.repay(task.Thread) {
			answer = s.parts.Tasks.Launch(context.WithoutCancel(ctx), task)
		}
	})

	s.parts.Gate.Lock()
	if answer.Outcome == peer.TaskDone {
		kept.stage = started
		s.parts.Gate.Unlock()
		return &StartResult{Epoch: task.Epoch}, nil
	}
	code, unproven := refusal(answer)
	ending := s.settle(cmd.Turn, turn.Page{State: turn.PageNotSubmitted, Code: code})
	s.parts.Gate.Unlock()
	s.parts.Log.Println("route task launch was not proven")
	proven := s.finish(ctx, ending)
	return nil, declined(code, unproven || !proven)
}

type RefuseCommand struct {
	Turn turn.ID
	// Code is the admission's own code, which the host reads.
	Code turn.Code
}

type RefuseResult struct {
	Host turn.Host
	Code turn.Code
}

// Refuse ends a begun turn whose task page was not admitted. Nothing was
// submitted, so the task its Begin admitted settles idle; a Cancel's result
// already written stands, by the registry's rule. The host's answer does not
// depend on either write.
func (s *Service) Refuse(ctx context.Context, cmd RefuseCommand) (*RefuseResult, error) {
	s.parts.Gate.Lock()
	kept := s.at(cmd.Turn, begun)
	if kept == nil || cmd.Code == "" {
		s.parts.Gate.Unlock()
		return nil, turn.TurnState
	}
	task := peer.TaskTurn{Thread: kept.thread, Admission: kept.task, Epoch: kept.epoch}
	settlement, alarm := s.refuse(cmd.Turn, cmd.Code)
	write := s.slot(kept.thread)
	s.parts.Gate.Unlock()
	s.stop(alarm)
	if settlement.Release {
		s.release(ctx, kept.key)
	}
	write.run(func() { s.settleTask(ctx, task, turn.TaskIdle) })
	return &RefuseResult{Host: settlement.Host, Code: settlement.Code}, nil
}

// refuse takes the Route's refusal of a claimed turn and forgets it. The gate is
// held.
func (s *Service) refuse(id turn.ID, code turn.Code) (turn.Settlement, client.Alarm) {
	next, settlement := s.route.Refuse(id, code)
	s.route = next
	return settlement, s.drop(id)
}
