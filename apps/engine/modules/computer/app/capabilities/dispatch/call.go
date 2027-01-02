package dispatch

import (
	"context"
	"slices"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// problem is the result of a call whose tool failed outside its work.
const problem = `{"content":[{"type":"text","text":"` + codeHandler + `"}],"isError":true}`

// Call is one call of a session. Cancel may come at any time; Run comes once.
type Call struct {
	session   *Session
	name      string
	arguments []byte
	entered   bool
	// number is its place among the calls of the session.
	number uint64
	// overdue says that the work goes on behind an answer that did not wait.
	overdue bool
	// effected says that the call was sent as an effect that may have happened.
	effected bool

	// before is closed when the call that was entered before this one and every
	// earlier one have their place at the engine or need none, placed when this
	// one has too: the engine gets the calls in the client's order.
	before <-chan struct{}
	placed chan struct{}
	// told takes one value: only its sender closes placed.
	told chan struct{}

	ctx    context.Context
	cancel context.CancelFunc
}

// Enter takes one call of a listed tool. From here on a session that closes
// waits for its Run.
func (s *Session) Enter(name string, arguments []byte) *Call {
	call := &Call{
		session:   s,
		name:      name,
		arguments: arguments,
		placed:    make(chan struct{}),
		told:      make(chan struct{}, 1),
	}
	call.ctx, call.cancel = context.WithCancel(context.WithValue(s.ctx, held{}, call))
	call.entered = s.enter(call)
	return call
}

// Run does the call and gives the result of tools/call as JSON, or one of the
// errors of the tools' port. A panic of the tools outside Run of their work is
// a problem in the result, which does not say what became of an effect.
func (c *Call) Run() (result []byte, err error) {
	defer func() {
		if recover() != nil {
			c.Undelivered()
			result, err = []byte(problem), nil
		}
		if !c.overdue {
			c.session.release(c)
		}
	}()
	return c.session.tools.Call(c.ctx, capabilityport.CallParams{
		Name:      c.name,
		Arguments: c.arguments,
	})
}

// Cancel withdraws the call. One that has not started is refused; one that has
// is unknown, and the engine is not told: it finishes what it does. The owner
// also cancels each call that it has answered, which lets the one whose
// outcome came next be answered.
func (c *Call) Cancel() {
	c.cancel()
}

// Undelivered is told of a call that has run and whose answer the client did
// not get: nobody then knows the outcome of an effect that may have happened.
func (c *Call) Undelivered() {
	if c.effected {
		c.session.doubt()
	}
}

// Cancelled reports whether nobody waits for the answer.
func (c *Call) Cancelled() bool {
	return c.ctx.Err() != nil
}

// place lets the calls behind this one go on.
func (c *Call) place() {
	select {
	case c.told <- struct{}{}:
		close(c.placed)
	default:
	}
}

// forgo ends the wait for a call that sends nothing more. One that never sent
// anything does not let the next one overtake those before it.
func (c *Call) forgo() {
	select {
	case <-c.before:
		c.place()
	default:
		go func() {
			<-c.before
			c.place()
		}()
	}
}

// held is the key under which the context of a call carries it to the passage.
type held struct{}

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

// tracked is the connection as the tools have it. What comes back for a call is
// noted in the order it came.
type tracked struct {
	clientport.Member
	session *Session
}

func (t tracked) Call(ctx context.Context, asked clientport.MemberCall) (clientport.MemberAnswer, error) {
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
