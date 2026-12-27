package dispatch

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// under starts one call that ends with an ok answer when it is let go.
func under(t *testing.T, session *Session, e *entry, effect bool) (answered <-chan string, letGo func()) {
	t.Helper()
	entered, held, out := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	e.call = func(ctx context.Context, _ []byte) []byte {
		return shown(e.session.Gate.Pass(ctx, &work{effect: effect, run: func(context.Context, capability.ToolAttempt) *document.Object {
			close(entered)
			<-held
			return said("ok", "")
		}}))
	}
	call := session.Enter("tool", nil)
	go func() { out <- run(call) }()
	<-entered
	return out, func() { close(held) }
}

func TestACallThatEndsInTimeKeepsItsOutcome(t *testing.T) {
	session, e, _ := started(t)
	answered, letGo := under(t, session, e, true)
	closing := make(chan struct{})
	go func() { session.Answer(); close(closing) }()
	<-session.Over()
	letGo()
	<-closing
	if got := <-answered; got != "ok " {
		t.Fatal(got)
	}
	if got := session.Leave(); got != (Departure{Verified: true, Left: true}) || e.closed != 1 || e.settled != 1 {
		t.Fatal(got, e.closed, e.settled)
	}
}

func TestACallThatDoesNotEndIsAnsweredWithoutItsOutcome(t *testing.T) {
	for _, c := range []struct {
		name     string
		effect   bool
		ends     bool
		answer   string
		expected Departure
		left     int
	}{
		{"a read that ends later", false, true, "unavailable " + codeStopping, Departure{Verified: true, Left: true}, 1},
		{"an effect that ends later", true, true, "unknown " + codeStopping, Departure{Verified: true, Left: true, Unresolved: true}, 1},
		{"an effect that never ends", true, false, "unknown " + codeStopping, Departure{Unresolved: true}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			session, e, timers := started(t)
			answered, letGo := under(t, session, e, c.effect)
			closing := make(chan struct{})
			go func() { session.Answer(); close(closing) }()
			fire(t, timers, answerWithin, 1)
			<-closing
			if got := <-answered; got != c.answer {
				t.Fatal(got)
			}
			if c.ends {
				letGo()
			} else {
				defer letGo()
				fire(t, timers, drainWithin, 1)
			}
			if got := session.Leave(); got != c.expected || len(e.left) != c.left {
				t.Fatal(got, e.left)
			}
		})
	}
}

func TestAStopRefusesNewCallsAndTakesTheOutcomeOfOthers(t *testing.T) {
	session, e, _ := started(t)
	answered, letGo := under(t, session, e, true)
	e.observed <- nil
	<-session.Over()
	letGo()
	if got := <-answered; got != "unknown "+codeStopping {
		t.Fatal(got)
	}
	late := session.Enter("tool", nil)
	e.call = func(ctx context.Context, _ []byte) []byte {
		return shown(e.session.Gate.Pass(ctx, &work{}))
	}
	if got := run(late); got != "refused "+codeStopping {
		t.Fatal(got)
	}
	session.Answer()
	if got := session.Leave(); got != (Departure{Verified: true, Left: true, Unresolved: true}) {
		t.Fatal(got)
	}
}

func TestAnEngineThatIsGoneIsNotLeft(t *testing.T) {
	session, e, _ := started(t)
	e.end()
	<-session.Over()
	session.Answer()
	if got := session.Leave(); got != (Departure{Verified: true, Lost: true}) || len(e.left) != 0 {
		t.Fatal(got, e.left)
	}
}

func TestAWatchThatWasNotTakenIsAskedAgain(t *testing.T) {
	session, e, timers := started(t)
	for i, code := range []string{"backpressure", "handler_backpressure"} {
		e.observed <- failure.New(failure.Unavailable, code)
		fire(t, timers, observeAgain, i+1)
	}
	select {
	case <-session.Over():
		t.Fatal("a read that nobody was asked counted as a Stop")
	default:
	}
	// Any other failure says nothing about a Stop, so it counts as one.
	e.observed <- failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_REVOKED")
	<-session.Over()
	if _, stopping := session.closing(); !stopping {
		t.Fatal("no Stop")
	}
}

func TestALeaveRefusedAsBusyIsAskedAgain(t *testing.T) {
	busy := failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_BUSY")
	for _, c := range []struct {
		name   string
		busy   int
		then   error
		asked  int
		wanted Departure
	}{
		{"twice", 2, nil, 3, Departure{Verified: true, Left: true}},
		{"always", 20, nil, leaveAgain + 1, Departure{}},
		{"then refused", 1, errors.New("other"), 2, Departure{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			session, e, timers := started(t)
			for range c.busy {
				e.leaves = append(e.leaves, busy)
			}
			e.leaves = append(e.leaves, c.then)
			session.Answer()
			out := make(chan Departure, 1)
			go func() { out <- session.Leave() }()
			for i := range min(c.busy, leaveAgain) {
				fire(t, timers, leavePause, i+1)
			}
			if got := <-out; got != c.wanted || len(e.left) != c.asked {
				t.Fatal(got, len(e.left))
			}
		})
	}
}

// Calls that a closing session gives up at once are answered in the order they
// came, and one whose answer is not taken holds up the next for a moment only.
func TestAClosingSessionAnswersInOrder(t *testing.T) {
	for _, stuck := range []bool{false, true} {
		session, e, timers := started(t)
		const count = 8
		held := make(chan struct{})
		entered := make(chan struct{})
		e.call = func(ctx context.Context, _ []byte) []byte {
			return shown(e.session.Gate.Pass(ctx, &work{run: func(context.Context, capability.ToolAttempt) *document.Object {
				entered <- struct{}{}
				<-held
				return said("ok", "")
			}}))
		}
		answered := make(chan int, count)
		for i := range count {
			call := session.Enter("tool", nil)
			go func() {
				run(call)
				answered <- i
				if !stuck {
					call.Cancel()
				}
			}()
			<-entered
		}
		go session.Answer()
		<-session.Over()
		fire(t, timers, answerWithin, 1)
		if got := <-answered; got != 0 {
			t.Fatal("first", got)
		}
		for i := 1; i < count; i++ {
			if stuck {
				fire(t, timers, turnWithin, i)
				<-answered
			} else if got := <-answered; got != i {
				t.Fatalf("%d instead of %d", got, i)
			}
		}
		close(held)
	}
}

// No call can be served before the engine was asked about a Stop.
func TestAStopIsWatchedForBeforeACallIsServed(t *testing.T) {
	e, _, service := opening("")
	e.asked = make(chan struct{})
	t.Cleanup(e.end)
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		if _, err := service.Start(context.Background(), StartCommand{File: "file"}); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-ready:
		t.Fatal("started before the question was out")
	case <-time.After(50 * time.Millisecond):
	}
	close(e.asked)
	<-ready
}

// Outcomes that arrive together are told in the order they arrived, whichever
// call is the first to go on. One that asks again has no outcome yet.
func TestOutcomesAreToldInTheOrderTheyCame(t *testing.T) {
	session, e, _ := started(t)
	e.call = func(ctx context.Context, arguments []byte) []byte {
		return shown(e.session.Gate.Pass(ctx, &work{run: func(ctx context.Context, _ capability.ToolAttempt) *document.Object {
			for range len(arguments) {
				_, _ = e.session.Member.Call(ctx, client.MemberCall{})
			}
			return said("ok", "")
		}}))
	}
	answered := make(chan string, 3)
	enter := func(name string, requests int) request {
		call := session.Enter("tool", make([]byte, requests))
		go func() { run(call); answered <- name; call.Cancel() }()
		return <-e.requests
	}
	again := enter("again", 2)
	again.Arrived()
	close(again.returns)
	last := <-e.requests
	younger, older := enter("younger", 1), enter("older", 1)
	older.Arrived()
	younger.Arrived()
	close(younger.returns)
	select {
	case name := <-answered:
		t.Fatal("too early:", name)
	case <-time.After(20 * time.Millisecond):
	}
	close(older.returns)
	last.Arrived()
	close(last.returns)
	for _, want := range []string{"older", "younger", "again"} {
		if got := <-answered; got != want {
			t.Errorf("%s instead of %s", got, want)
		}
	}
}

// The engine gets what the client asked in the client's order, whichever call
// runs first. A call that asks the engine nothing lets nobody overtake those
// before it.
func TestCallsReachTheEngineInTheClientsOrder(t *testing.T) {
	session, e, _ := started(t)
	e.call = func(ctx context.Context, arguments []byte) []byte {
		return shown(e.session.Gate.Pass(ctx, &work{run: func(ctx context.Context, _ capability.ToolAttempt) *document.Object {
			for range len(arguments) {
				_, _ = e.session.Member.Call(ctx, client.MemberCall{})
			}
			return said("ok", "")
		}}))
	}
	first, silent, third := session.Enter("tool", make([]byte, 2)), session.Enter("tool", nil), session.Enter("tool", make([]byte, 1))
	may := func(asked request) bool {
		select {
		case <-asked.After:
			return true
		case <-time.After(20 * time.Millisecond):
			return false
		}
	}
	ended := make(chan struct{}, 3)
	go func() { run(third); ended <- struct{}{} }()
	last := <-e.requests
	run(silent)
	if may(last) {
		t.Fatal("the third call overtakes the first")
	}
	go func() { run(first); ended <- struct{}{} }()
	asked := <-e.requests
	if !may(asked) {
		t.Fatal("the first call waits")
	}
	asked.Placed()
	if !may(last) {
		t.Fatal("the third call waits for more than the first one's place")
	}
	last.Placed()
	close(last.returns)
	close(asked.returns)
	again := <-e.requests
	if !may(again) {
		t.Fatal("a second request waits")
	}
	again.Placed()
	close(again.returns)
	<-ended
	<-ended
}

// The connection is told when nobody waits any more, so that a request which is
// still waiting to be written is not sent.
func TestACancelledCallWithdrawsItsRequest(t *testing.T) {
	session, e, _ := started(t)
	call := session.Enter("tool", nil)
	out := make(chan string, 1)
	go func() {
		// The tool reaches the connection with the context of its work.
		out <- string(shown(session.Pass(call.ctx, &work{effect: true, run: func(ctx context.Context, _ capability.ToolAttempt) *document.Object {
			_, _ = e.session.Member.Call(ctx, client.MemberCall{Method: "one"})
			return said("ok", "")
		}})))
	}()
	asked := <-e.requests
	select {
	case <-asked.Withdrawn:
		t.Fatal("withdrawn before the cancellation")
	default:
	}
	call.Cancel()
	select {
	case <-asked.Withdrawn:
	case <-time.After(20 * time.Second):
		t.Fatal("not withdrawn")
	}
	close(asked.returns)
	<-out
}

// An answer that the client did not get hides the outcome of an effect that may
// have happened, and of nothing else.
func TestAnUndeliveredEffectHasNoKnownOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		effect     bool
		status     string
		unresolved bool
	}{
		"an effect":   {true, "ok", true},
		"a read":      {false, "ok", false},
		"refused":     {true, "refused", false},
		"unavailable": {true, "unavailable", false},
		"unsupported": {true, "unsupported", false},
	} {
		session, e, _ := started(t)
		e.call = func(ctx context.Context, _ []byte) []byte {
			return shown(e.session.Gate.Pass(ctx, &work{effect: c.effect, run: func(context.Context, capability.ToolAttempt) *document.Object {
				return said(c.status, "")
			}}))
		}
		call := session.Enter("tool", nil)
		run(call)
		call.Undelivered()
		session.Answer()
		if got := session.Leave(); got.Unresolved != c.unresolved {
			t.Error(name, got)
		}
	}
}
