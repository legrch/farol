package dispatch

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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
