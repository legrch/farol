package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type SettleCommand struct {
	Turn turn.ID
	Page turn.Page
}

type SettleResult struct {
	Host turn.Host
	Code turn.Code
	// Acknowledge: the context delivered with the turn reached its
	// conversation.
	Acknowledge bool
}

// Settle ends the page run of a turn. The record is released first, then the
// task registry is written; the host's answer, and whether the delivered context
// is acknowledged, are returned after both. A release or registry write that
// fails does not change that answer.
//
// A record that stays refuses a repeat of the turn. A registry write that
// certainly was not stored, and may be later, is owed and sent again. One that
// stays unmade leaves the task running, which a later start restores as unknown.
func (s *Service) Settle(ctx context.Context, cmd SettleCommand) (*SettleResult, error) {
	s.parts.Gate.Lock()
	if s.at(cmd.Turn, started) == nil {
		s.parts.Gate.Unlock()
		return nil, turn.TurnState
	}
	ending := s.settle(cmd.Turn, cmd.Page)
	s.parts.Gate.Unlock()
	s.finish(ctx, ending)
	return &SettleResult{ending.settlement.Host, ending.settlement.Code, ending.settlement.Acknowledge}, nil
}

// settlement is what a settle transition left to do outside the gate.
type settlement struct {
	settlement turn.Settlement
	key        string
	task       peer.TaskTurn
	write      *slot
	alarm      client.Alarm
}

// settle takes the transition and the turn's place among the registry writes of
// its thread. The gate is held, and the turn's page turn exists.
func (s *Service) settle(id turn.ID, page turn.Page) settlement {
	kept := s.turns[id]
	next, answer := s.route.Settle(id, page)
	s.route = next
	kept.stage = returned
	ending := settlement{settlement: answer, key: kept.key, write: s.slot(kept.thread),
		task: peer.TaskTurn{Thread: kept.thread, Admission: kept.task, Epoch: kept.epoch}}
	if answer.Host != turn.HostWaiting {
		ending.alarm = s.drop(id)
	}
	return ending
}

// finish does what a settlement left to do, and says whether the record and the
// registry are both proven: nothing written stays and nothing is in doubt.
func (s *Service) finish(ctx context.Context, ending settlement) (proven bool) {
	s.stop(ending.alarm)
	proven = !ending.settlement.Release || s.release(ctx, ending.key)
	// The registry gets every settled turn. It is left untouched only where a
	// proven Stop already decided the task, which the registry keeps; if it did
	// not record that Stop, unknown is the safe word.
	result := turn.TaskUnknown
	if ending.settlement.Task == turn.TaskIdle {
		result = turn.TaskIdle
	}
	ending.write.run(func() {
		// A settlement that may have been written is as unproven as the turn's
		// other writes.
		outcome := s.settleTask(ctx, ending.task, result)
		proven = proven && (outcome == peer.TaskDone || outcome == peer.TaskRefused)
	})
	return proven
}
