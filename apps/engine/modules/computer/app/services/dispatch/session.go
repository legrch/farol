package dispatch

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

const (
	// observeAgain is when a read that nobody was asked is asked again.
	observeAgain = 250 * time.Millisecond
	// answerWithin is how long a closing session waits before it answers the
	// calls under way without their outcome, and drainWithin how long for the
	// calls themselves to end.
	answerWithin = time.Second
	drainWithin  = 4 * time.Second
	// settleWithin bounds what the tools finish before the leave.
	settleWithin = 250 * time.Millisecond
	// turnWithin is how long a call lets those whose outcome came before its own
	// be answered first. It is far more than such a call needs, and little
	// enough where that one goes on to ask the engine again.
	turnWithin = 25 * time.Millisecond
	// The engine refuses a leave while it still works on a call of this
	// connection. It is asked again this often, this far apart.
	leaveAgain = 8
	leavePause = 250 * time.Millisecond
)

// Session is one joined connection. Its owner serves calls until Over closes or
// it has its own reason to end, then calls Answer and Leave, each once.
type Session struct {
	member client.Member
	tools  capability.ToolRegistry
	settle func(context.Context)
	timers client.Timers
	// withTimeout bounds what the tools finish.
	withTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	ctx         context.Context

	// serving ends when no call may start any more; end ends it.
	serving context.Context
	end     context.CancelFunc
	// late is closed when the calls still under way are to be answered without
	// their outcome, idle when a closed session has no call under way, watched
	// when the watch has returned.
	late, idle, watched chan struct{}

	mu lock
	// closed refuses every new call. stopping says that a Stop closed it.
	closed, stopping bool
	// calls are those whose work has not ended.
	calls map[*Call]struct{}
	// entries counts them all.
	entries uint64
	// last is placed of the latest call, closed before the first.
	last <-chan struct{}
	// arrived are the calls whose outcome is here, in the order it came.
	arrived []*Call
	// unresolved says that an effect ended without a known outcome.
	unresolved bool
	// sent are the effects this connection may have had, by family and
	// operation; order is their age.
	sent  map[string]*mark
	order []string

	drain     <-chan time.Time
	stopDrain func() bool
}

// Tools is the result of tools/list as JSON.
func (s *Session) Tools() []byte { return s.tools.List() }

// Over is closed when the session serves no longer: a Stop arrived, the
// connection ended or the engine stopped answering.
func (s *Session) Over() <-chan struct{} { return s.serving.Done() }

// Answer refuses every new call and waits until every call under way can be
// answered, each with its outcome or, after a second, without it.
func (s *Session) Answer() {
	s.close(false)
	s.drain, s.stopDrain = s.timers.Timer(drainWithin)
	due, stop := s.timers.Timer(answerWithin)
	defer stop()
	select {
	case <-s.idle:
	case <-due:
		s.mu.Lock()
		under := make([]*Call, 0, len(s.calls))
		for call := range s.calls {
			under = append(under, call)
		}
		slices.SortFunc(under, func(a, b *Call) int { return cmp.Compare(a.number, b.number) })
		s.mu.Unlock()
		for _, call := range under {
			s.arrive(call)
		}
		close(s.late)
	}
}

// Departure is how a session ended.
type Departure struct {
	// Verified says that every call ended and that a connection which was
	// still there was left.
	Verified bool
	// Left says that the engine admitted the leave, Unresolved what it was told
	// about the effects.
	Left, Unresolved bool
	// Lost says that the connection ended before the session let go of it.
	Lost bool
}

// Leave waits for the calls under way, then leaves the engine once and closes
// the connection. A session whose calls did not all end, or whose connection is
// gone, does not leave: it is one that crashed, and the engine keeps its marker.
func (s *Session) Leave() Departure {
	defer s.stopDrain()
	drained := true
	select {
	case <-s.idle:
	case <-s.drain:
		select {
		case <-s.idle:
		default:
			drained = false
		}
	}
	settling, stop := s.withTimeout(s.ctx, settleWithin)
	s.settle(settling)
	stop()
	s.mu.Lock()
	departure := Departure{Unresolved: s.unresolved}
	s.mu.Unlock()
	connected := !s.ended()
	if drained && connected {
		var err error
		departure.Unresolved, err = s.leave(departure.Unresolved)
		departure.Left = err == nil
	}
	departure.Verified = drained && (departure.Left || !connected)
	departure.Lost = s.ended()
	_ = s.member.Close()
	<-s.watched
	return departure
}

func (s *Session) leave(unresolved bool) (told bool, err error) {
	for again := leaveAgain; ; again-- {
		told, err = s.member.Leave(s.ctx, unresolved)
		if again == 0 || !coded(err, "COMPUTER_MCP_MEMBER_BUSY") {
			return told, err
		}
		s.pause(leavePause)
	}
}

// pause waits, but no longer than the connection lasts.
func (s *Session) pause(length time.Duration) {
	due, withdraw := s.timers.Timer(length)
	defer withdraw()
	select {
	case <-due:
	case <-s.member.Done():
	}
}

// watch asks again and again until a Stop arrives. A read that was asked and
// failed says nothing about a Stop, so it counts as one. An engine that holds the
// read for too long ends the connection. asked gets a value when the first read
// is out or failed.
func (s *Session) watch(asked chan<- struct{}) {
	defer close(s.watched)
	out := func() {
		select {
		case asked <- struct{}{}:
		default:
		}
	}
	for {
		stopping, err := s.member.Observe(s.ctx, out)
		out()
		switch {
		case s.isClosed():
			return
		case err == nil && !stopping:
		case coded(err, "backpressure"), coded(err, "handler_backpressure"):
			// The read never left this process, or the engine did not take it.
			s.pause(observeAgain)
		default:
			s.close(!s.ended())
			return
		}
	}
}

// coded reports a failure of this code.
func coded(err error, code string) bool {
	var classified *failure.Error
	return errors.As(err, &classified) && classified.Code() == code
}

// close refuses new calls from here on. Only the first close has a reason.
func (s *Session) close(stopping bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed, s.stopping = true, stopping
	s.end()
	if len(s.calls) == 0 {
		close(s.idle)
	}
}

func (s *Session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Session) ended() bool {
	select {
	case <-s.member.Done():
		return true
	default:
		return false
	}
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

// closing reports a session that lets go of its reads, and whether a Stop was
// the reason.
func (s *Session) closing() (closing, stopping bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed || s.ended(), s.stopping
}

func (s *Session) doubt() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unresolved = true
}

// lock guards state: the one value in it is the right to use that state.
type lock chan struct{}

func newLock() lock { return make(lock, 1) }

func (l lock) Lock()   { l <- struct{}{} }
func (l lock) Unlock() { <-l }
