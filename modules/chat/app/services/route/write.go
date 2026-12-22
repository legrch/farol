package route

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

// The writes that follow a transition. The task registry calls of a thread leave
// one at a time, in the order of the transitions that decided them.

// slot is one call's place in the line of its thread. Every slot taken is run.
type slot struct {
	before, done chan struct{}
}

// slot takes the next place. The gate is held, in the same hold as the
// transition that decided the call.
func (s *Service) slot(thread string) *slot {
	place := &slot{before: s.writes[thread], done: make(chan struct{})}
	s.writes[thread] = place.done
	return place
}

func (w *slot) run(call func()) {
	if w.before != nil {
		<-w.before
	}
	defer close(w.done)
	call()
}

// release removes the record of a turn that provably never reached the provider.
// One that stays refuses the repeat of its turn.
func (s *Service) release(ctx context.Context, key string) {
	if s.parts.Records.Release(context.WithoutCancel(ctx), key) != repo.TurnReleased {
		s.parts.Log.Println("route turn record was not released")
	}
}

// settleTask writes a settled turn. A caller that gave up does not stop it.
func (s *Service) settleTask(ctx context.Context, task peer.TaskTurn, result turn.Write) {
	if s.parts.Tasks.Settle(context.WithoutCancel(ctx), task, result).Outcome != peer.TaskDone {
		s.parts.Log.Println("route task settlement was not written")
	}
}
