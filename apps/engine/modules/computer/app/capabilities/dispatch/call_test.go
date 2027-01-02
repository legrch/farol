package dispatch

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Calls that a closing session gives up at once are answered in the order they
// came, and one whose answer is not taken holds up the next for a moment only.
func TestAClosingSessionAnswersInOrder(t *testing.T) {
	for _, stuck := range []bool{false, true} {
		session, e, timers := started(t)
		const count = 8
		held := make(chan struct{})
		entered := make(chan struct{})
		e.call = func(ctx context.Context, _ []byte) []byte {
			return shown(e.session.Gate.Pass(ctx, &work{run: func(context.Context, capabilityport.ToolAttempt) *document.Object {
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

// Outcomes that arrive together are told in the order they arrived, whichever
// call is the first to go on. One that asks again has no outcome yet.
func TestOutcomesAreToldInTheOrderTheyCame(t *testing.T) {
	session, e, _ := started(t)
	e.call = func(ctx context.Context, arguments []byte) []byte {
		return shown(e.session.Gate.Pass(ctx, &work{run: func(ctx context.Context, _ capabilityport.ToolAttempt) *document.Object {
			for range len(arguments) {
				_, _ = e.session.Member.Call(ctx, clientport.MemberCall{})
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
		return shown(e.session.Gate.Pass(ctx, &work{run: func(ctx context.Context, _ capabilityport.ToolAttempt) *document.Object {
			for range len(arguments) {
				_, _ = e.session.Member.Call(ctx, clientport.MemberCall{})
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
		out <- string(shown(e.session.Gate.Pass(call.ctx, &work{
			effect: true,
			run: func(ctx context.Context, _ capabilityport.ToolAttempt) *document.Object {
				_, _ = e.session.Member.Call(ctx, clientport.MemberCall{Method: "one"})
				return said("ok", "")
			},
		})))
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
			return shown(e.session.Gate.Pass(ctx, &work{
				effect: c.effect,
				run: func(context.Context, capabilityport.ToolAttempt) *document.Object {
					return said(c.status, "")
				},
			}))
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

func TestAPanicOfTheToolsIsAProblemAndEndsTheCall(t *testing.T) {
	session, e, _ := started(t)
	e.call = func(context.Context, []byte) []byte { panic("secret") }
	if got := run(session.Enter("tool", nil)); got != problem {
		t.Fatal(got)
	}
	session.Answer()
	if got := session.Leave(); !got.Verified {
		t.Fatal("the call stayed under way")
	}
}

func TestAPanicAfterAnEffectLeavesItUnresolved(t *testing.T) {
	session, e, _ := started(t)
	e.call = func(ctx context.Context, _ []byte) []byte {
		e.session.Gate.Pass(ctx, &work{
			effect: true,
			run:    func(context.Context, capabilityport.ToolAttempt) *document.Object { return said("ok", "") },
		})
		panic("secret")
	}
	if got := run(session.Enter("tool", nil)); got != problem {
		t.Fatal(got)
	}
	session.Answer()
	if got := session.Leave(); !got.Unresolved {
		t.Fatal("nobody was told what became of the effect", got)
	}
}
