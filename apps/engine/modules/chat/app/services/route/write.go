package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The writes that follow a transition. The task registry calls of a thread leave
// one at a time, in the order of the transitions that decided them, and none of
// its writes passes one the thread still owes (later.go).

// slot is one call's place in the line of its thread. Every slot taken is run.
type slot struct {
	owner        *Service
	thread       string
	before, done chan struct{}
}

// slot takes the next place. The gate is held, in the same hold as the
// transition that decided the call.
func (s *Service) slot(thread string) *slot {
	place := &slot{owner: s, thread: thread, before: s.writes[thread], done: make(chan struct{})}
	s.writes[thread] = place.done
	return place
}

func (w *slot) run(call func()) {
	if w.before != nil {
		<-w.before
	}
	defer w.leave()
	call()
}

// leave frees the next place, and forgets the line that has none.
func (w *slot) leave() {
	w.owner.parts.Gate.Lock()
	defer w.owner.parts.Gate.Unlock()
	if w.owner.writes[w.thread] == w.done {
		delete(w.owner.writes, w.thread)
	}
	close(w.done)
}

// release removes the record of a turn that provably never reached the provider,
// and says whether it is proven gone. One that stays refuses the repeat of its
// turn.
func (s *Service) release(ctx context.Context, key string) bool {
	if s.parts.Records.Release(context.WithoutCancel(ctx), key) != repo.TurnReleased {
		s.parts.Log.Println("route turn record was not released")
		return false
	}
	return true
}

// settleTask writes a settled turn, or keeps it as owed. A caller that gave up
// does not stop it.
func (s *Service) settleTask(ctx context.Context, task peer.TaskTurn, result turn.Write) peer.TaskOutcome {
	ctx = context.WithoutCancel(ctx)
	return s.pay(task.Thread, owed{send: func() peer.TaskAnswer {
		answer := s.parts.Tasks.Settle(ctx, task, result)
		if answer.Outcome != peer.TaskDone {
			s.parts.Log.Println("route task settlement was not written")
		}
		return answer
	}})
}
