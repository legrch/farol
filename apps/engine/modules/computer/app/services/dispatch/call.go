package dispatch

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func (t tracked) Call(ctx context.Context, asked client.MemberCall) (client.MemberAnswer, error) {
	if call, _ := ctx.Value(held{}).(*Call); call != nil {
		// A call that asks again has no outcome yet.
		t.session.forget(call)
		asked.Arrived = func() { t.session.arrive(call) }
		// A call that is cancelled while it waits to be written is not sent.
		asked.Withdrawn = call.ctx.Done()
		asked.After, asked.Placed = call.before, call.place
	}
	return t.Member.Call(ctx, asked)
}

// enter counts a call as under way, false where none may start.
func (s *Session) enter(call *Call) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ended() {
		return false
	}
	call.before, s.last = s.last, call.placed
	s.entries++
	call.number = s.entries
	s.calls[call] = struct{}{}
	return true
}

// tracked is the connection as the tools have it. What comes back for a call is
// noted in the order it came.
type tracked struct {
	client.Member
	session *Session
}

func (s *Session) arrive(call *Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.arrived, call) {
		s.arrived = append(slices.DeleteFunc(s.arrived, (*Call).Cancelled), call)
	}
}

func (s *Session) forget(call *Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.arrived = slices.DeleteFunc(s.arrived, func(one *Call) bool { return one == call })
}

// turn lets the calls whose outcome came before this one's be answered first, so
// that the client and the log are told in that order. One that is not answered
// holds up the others for a moment only.
func (s *Session) turn(call *Call) {
	s.mu.Lock()
	before := slices.Clone(s.arrived[:max(0, slices.Index(s.arrived, call))])
	s.mu.Unlock()
	if len(before) == 0 {
		return
	}
	due, stop := s.timers.Timer(turnWithin)
	defer stop()
	for _, one := range before {
		select {
		case <-one.ctx.Done():
		case <-due:
			return
		}
	}
}

func (s *Session) release(call *Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, under := s.calls[call]; !under {
		return
	}
	delete(s.calls, call)
	call.forgo()
	if s.closed && len(s.calls) == 0 {
		close(s.idle)
	}
}
