package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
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
// is also asked to settle that epoch, since the task may be marked running. One
// that names no admission yet is asked once it does, and the thread takes no
// turn until then.
//
// A thread that still owes the registry a write after one more attempt is
// refused before it is numbered: numbering drops a Stop still out for the turn
// before, and no successor began. A write already in line can fail only after the
// number is taken. Nothing is begun past it, but a Stop unanswered by then no
// longer counts.
func (s *Service) Begin(ctx context.Context, cmd BeginCommand) (*BeginResult, error) {
	s.parts.Gate.Lock()
	var kept *held
	var next turn.Route
	var step turn.Step
	for tried := false; ; tried = true {
		if kept = s.at(cmd.Turn, admitted); kept == nil {
			s.parts.Gate.Unlock()
			return nil, turn.TurnState
		}
		next, step = s.route.Claim(cmd.Turn)
		if tried || step.Code != "" || s.unsettled[kept.thread] || s.debts[kept.thread] == nil {
			break
		}
		// Nothing of the claim is kept while the thread's debt is sent.
		thread := kept.thread
		place := s.slot(thread)
		s.parts.Gate.Unlock()
		place.run(func() { s.repay(thread) })
		s.parts.Gate.Lock()
	}
	s.route = next
	if step.Code != "" {
		alarm := s.drop(cmd.Turn)
		s.parts.Gate.Unlock()
		s.stop(alarm)
		unproven := step.Release && !s.release(ctx, kept.key)
		return nil, declined(step.Code, unproven)
	}
	code := turn.ThreadBusy
	switch {
	case s.unsettled[kept.thread]:
	case s.debts[kept.thread] != nil:
		code = unsaved
	default:
		next, step = s.route.Advance(cmd.Turn)
		s.route, code = next, step.Code
	}
	if code != "" {
		settlement, alarm := s.refuse(cmd.Turn, code)
		s.parts.Gate.Unlock()
		s.stop(alarm)
		unproven := settlement.Release && !s.release(ctx, kept.key)
		return nil, declined(code, unproven)
	}
	kept.stage, kept.epoch = beginning, step.Epoch
	thread, epoch := kept.thread, step.Epoch
	write := s.slot(thread)
	s.parts.Gate.Unlock()

	// A write ahead in the line may have left a debt since the thread was
	// numbered.
	answer := peer.TaskBegun{Answer: behind}
	write.run(func() {
		if s.repay(thread) {
			answer = s.parts.Tasks.Begin(context.WithoutCancel(ctx), thread, epoch)
		}
	})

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
	switch {
	case unproven && answer.Admission != "":
		settle = s.slot(thread)
	case answer.Late != nil:
		// Counted also in a closing Service: its Close waits for this one too.
		s.unsettled[thread] = true
		s.running++
		go s.reconcile(context.WithoutCancel(ctx), thread, epoch, answer.Late)
	}
	s.parts.Gate.Unlock()

	s.stop(alarm)
	removed := !settlement.Release || s.release(ctx, kept.key)
	if unproven {
		s.parts.Log.Println("route task begin was not proven")
	}
	if settle != nil {
		// Nothing was sent, so the task is left idle.
		settle.run(func() {
			s.settleTask(ctx, peer.TaskTurn{Thread: thread, Admission: answer.Admission, Epoch: epoch}, turn.TaskIdle)
		})
	}
	return nil, declined(code, unproven || !removed)
}

// reconcile leaves idle the task that a begin admitted after its answer. It
// takes the thread's next place, so no later turn's write comes before it.
func (s *Service) reconcile(ctx context.Context, thread string, epoch uint64, late <-chan string) {
	defer s.leave()
	admission := <-late
	s.parts.Gate.Lock()
	var settle *slot
	if admission != "" {
		settle = s.slot(thread)
	}
	delete(s.unsettled, thread)
	s.parts.Gate.Unlock()
	if settle == nil {
		return
	}
	settle.run(func() {
		s.settleTask(ctx, peer.TaskTurn{Thread: thread, Admission: admission, Epoch: epoch}, turn.TaskIdle)
	})
	s.parts.Host.Changed()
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
