package dispatch

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

const (
	// observeWithin is six times what the engine holds a waiting read for, so
	// that only a dead one misses it.
	observeWithin = 30 * time.Second
	// observeAgain is when a read that nobody was asked is asked again.
	observeAgain = 250 * time.Millisecond
	// answerWithin is how long a closing session waits before it answers the
	// calls under way without their outcome, and drainWithin how long for the
	// calls themselves to end.
	answerWithin = time.Second
	drainWithin  = 4 * time.Second
	// settleWithin bounds what the tools finish before the leave.
	settleWithin = 250 * time.Millisecond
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
	ctx    context.Context

	// serving ends when no call may start any more; end ends it.
	serving context.Context
	end     context.CancelFunc
	// late is closed when the calls still under way are to be answered without
	// their outcome, idle when a closed session has no call under way, watched
	// when the watch has returned.
	late, idle, watched chan struct{}

	mu sync.Mutex
	// closed refuses every new call. stopping says that a Stop closed it.
	closed, stopping bool
	// calls are those whose work has not ended.
	calls map[*Call]struct{}
	// unresolved says that an effect ended without a known outcome.
	unresolved bool
	// sent are the effects this connection may have had, by family and
	// operation; order is their age.
	sent  map[string]*mark
	order []string

	drain     <-chan time.Time
	stopDrain func() bool
}

// Tools are the tools in the order a client sees them.
func (s *Session) Tools() []capability.Tool { return s.tools.List(s.member.Capabilities()) }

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
	settling, stop := within(s.ctx, s.timers, settleWithin)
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

func (s *Session) join(ctx context.Context, digest string) error {
	bounded, stop := within(ctx, s.timers, memberWithin)
	defer stop()
	return s.member.Join(bounded, digest)
}

func (s *Session) leave(unresolved bool) (told bool, err error) {
	for again := leaveAgain; ; again-- {
		bounded, stop := within(s.ctx, s.timers, memberWithin)
		told, err = s.member.Leave(bounded, unresolved)
		stop()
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
// failed says nothing about a Stop, so it counts as one.
func (s *Session) watch() {
	defer close(s.watched)
	for {
		bounded, stop := within(s.ctx, s.timers, observeWithin)
		stopping, err := s.member.Observe(bounded)
		silent := err != nil && bounded.Err() != nil
		stop()
		switch {
		case s.isClosed():
			return
		case silent:
			// The engine no longer answers: every call under way is unknown.
			_ = s.member.Close()
			s.close(false)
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
	s.calls[call] = struct{}{}
	return true
}

func (s *Session) release(call *Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, under := s.calls[call]; !under {
		return
	}
	delete(s.calls, call)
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
