package dispatch

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// under starts one call that ends with an ok answer when it is let go.
func under(t *testing.T, session *Session, e *entry, effect bool) (answered <-chan string, letGo func()) {
	t.Helper()
	entered, held, out := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	e.call = func(ctx context.Context, _ []byte) capability.ToolResult {
		return shown(e.session.Gate.Pass(ctx, &work{effect: effect, run: func(context.Context, capability.ToolAttempt) (capability.ToolAnswer, error) {
			close(entered)
			<-held
			return capability.ToolAnswer{Status: "ok"}, nil
		}}))
	}
	call := session.Enter("id", "tool", nil)
	go func() { out <- string(call.Run().Body) }()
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
	late := session.Enter("late", "tool", nil)
	e.call = func(ctx context.Context, _ []byte) capability.ToolResult {
		return shown(e.session.Gate.Pass(ctx, &work{}))
	}
	if got := string(late.Run().Body); got != "refused "+codeStopping {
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

func TestAnEngineThatDoesNotAnswerTheWatchIsGone(t *testing.T) {
	session, e, timers := started(t)
	fire(t, timers, observeWithin, 1)
	<-session.Over()
	select {
	case <-e.Done():
	default:
		t.Fatal("the connection stayed")
	}
	session.Answer()
	if got := session.Leave(); !got.Lost || got.Left {
		t.Fatal(got)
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
			// The first timer of this length bounds what the tools settle.
			for i := range min(c.busy, leaveAgain) {
				fire(t, timers, leavePause, i+2)
			}
			if got := <-out; got != c.wanted || len(e.left) != c.asked {
				t.Fatal(got, len(e.left))
			}
		})
	}
}

func TestWithinEndsByItsTimerAndByItsStop(t *testing.T) {
	_, _, timers := started(t)
	bounded, stop := within(context.Background(), timers, time.Hour)
	fire(t, timers, time.Hour, 1)
	<-bounded.Done()
	stop()
	bounded, stop = within(context.Background(), timers, time.Minute)
	stop()
	<-bounded.Done()
}
