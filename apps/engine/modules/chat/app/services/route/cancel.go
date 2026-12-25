package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type CancelCommand struct {
	Thread string
	// Epoch numbers the turn the owner saw.
	Epoch uint64
}

type CancelResult struct{ Stop turn.Stop }

// asked is one Stop that is out. done is closed once answer is set.
type asked struct {
	done   chan struct{}
	answer turn.Stop
}

// Cancel cancels the turn numbered Epoch. One Stop of a turn is out at a time and
// its answer is every joined Cancel's. A caller that gives up hears unknown, and
// the attempt goes on: its answer still reaches the others and the task.
func (s *Service) Cancel(ctx context.Context, cmd CancelCommand) (*CancelResult, error) {
	s.parts.Gate.Lock()
	next, answer := s.route.Cancel(cmd.Thread, cmd.Epoch)
	s.route = next
	switch answer.Stop {
	case turn.StopJoin:
		out := s.stops[answer.Request]
		s.parts.Gate.Unlock()
		return await(ctx, out), nil
	case turn.StopAsk, turn.StopCancelled:
	default:
		s.parts.Gate.Unlock()
		return &CancelResult{answer.Stop}, nil
	}
	task := peer.TaskTurn{Thread: cmd.Thread, Epoch: cmd.Epoch}
	if kept := s.current(cmd.Thread, cmd.Epoch); kept != nil {
		task.Admission = kept.task
	}
	write := s.slot(cmd.Thread)
	if answer.Stop == turn.StopCancelled {
		// Nothing was sent, so no page is touched.
		var ticket peer.TaskTicket
		s.parts.Gate.Unlock()
		write.run(func() {
			ticket = s.startCancel(ctx, task)
			s.finishCancel(ctx, ticket, task, cmd.Epoch, turn.TaskCancelled)
		})
		return &CancelResult{answer.Stop}, nil
	}
	out := &asked{done: make(chan struct{})}
	s.stops[answer.Request] = out
	// A closed Service starts no goroutine: the caller makes the attempt.
	closing := s.closed != nil
	if !closing {
		s.running++
	}
	s.parts.Gate.Unlock()
	attempt := func(life context.Context) { s.attempt(life, task, answer.Request, write, out) }
	if closing {
		attempt(ctx)
	} else {
		go func() {
			defer s.leave()
			attempt(s.life)
		}()
	}
	return await(ctx, out), nil
}

func await(ctx context.Context, out *asked) *CancelResult {
	select {
	case <-out.done:
	case <-ctx.Done():
		// A click may have run; the answer is not this caller's to wait for.
		select {
		case <-out.done:
		default:
			return &CancelResult{turn.StopUnknown}
		}
	}
	return &CancelResult{out.answer}
}

// attempt asks the page for one Stop, between the two registry calls of its
// Cancel, and hands the Route's answer to all who wait.
func (s *Service) attempt(ctx context.Context, task peer.TaskTurn, request turn.StopID, write *slot, out *asked) {
	var ticket peer.TaskTicket
	write.run(func() { ticket = s.startCancel(ctx, task) })

	// Without a ticket nothing is clicked: the result could not be written. Nor
	// is a later turn's page clicked for this one.
	evidence := turn.StopChanged
	if ticket.Answer.Outcome == peer.TaskDone {
		s.parts.Gate.Lock()
		same := s.route.Epoch(task.Thread) == task.Epoch
		s.parts.Gate.Unlock()
		if same {
			evidence = s.parts.Page.Stop(ctx, task.Thread, task.Epoch)
		}
	}

	s.parts.Gate.Lock()
	next, answer, result := s.route.Stopped(task.Thread, request, evidence)
	s.route = next
	delete(s.stops, request)
	var finish *slot
	now := s.route.Epoch(task.Thread)
	if result != turn.TaskUntouched {
		finish = s.slot(task.Thread)
	}
	s.parts.Gate.Unlock()

	if finish != nil {
		finish.run(func() { s.finishCancel(ctx, ticket, task, now, result) })
	}
	out.answer = answer
	close(out.done)
}

// startCancel takes the ticket of a Cancel. It runs in the thread's line. None
// is asked while a Cancel's result is owed: the registry refuses that result
// once a newer ticket is out.
func (s *Service) startCancel(ctx context.Context, task peer.TaskTurn) peer.TaskTicket {
	if s.owesCancel(task.Thread) {
		s.repay(task.Thread)
	}
	ticket := peer.TaskTicket{Answer: behind}
	if !s.owesCancel(task.Thread) {
		ticket = s.parts.Tasks.StartCancel(context.WithoutCancel(ctx), task)
	}
	if ticket.Answer.Outcome != peer.TaskDone {
		s.parts.Log.Println("route task cancel was not started")
	}
	return ticket
}

// finishCancel writes a Cancel's result under its ticket, if there is one, or
// keeps it as owed. It runs in the thread's line.
func (s *Service) finishCancel(ctx context.Context, ticket peer.TaskTicket, task peer.TaskTurn, now uint64, result turn.Write) {
	if ticket.Answer.Outcome != peer.TaskDone {
		return
	}
	cancel := peer.TaskCancel{Turn: task, Ticket: ticket.Ticket, Now: now, Result: result}
	ctx = context.WithoutCancel(ctx)
	s.pay(task.Thread, owed{cancel: true, send: func() peer.TaskAnswer {
		answer := s.parts.Tasks.FinishCancel(ctx, cancel)
		if answer.Outcome != peer.TaskDone {
			s.parts.Log.Println("route task cancel was not written")
		}
		return answer
	}})
	// Whoever asked may have had its answer before this write.
	s.parts.Host.Changed()
}
