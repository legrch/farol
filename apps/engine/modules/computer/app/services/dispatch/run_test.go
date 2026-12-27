package dispatch

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// work is one call: its answers are the status and the code.
type work struct {
	effect    bool
	operation string
	run       func(context.Context, capability.ToolAttempt) (capability.ToolAnswer, error)
	finished  int
	resent    bool
}

func (w *work) Effect() capability.ToolEffect {
	return capability.ToolEffect{Effect: w.effect, Changes: w.effect, Family: "family", OperationID: w.operation}
}

func (w *work) Run(ctx context.Context, attempt capability.ToolAttempt) (capability.ToolAnswer, error) {
	if w.run == nil {
		return capability.ToolAnswer{Status: "ok"}, nil
	}
	return w.run(ctx, attempt)
}

func (w *work) Fail(_ capability.ToolAttempt, status, code string) capability.ToolAnswer {
	return capability.ToolAnswer{Status: status, Code: code}
}

func (w *work) Finish(_ context.Context, attempt capability.ToolAttempt, answer capability.ToolAnswer) capability.ToolAnswer {
	w.finished++
	w.resent = attempt.Resent
	return answer
}

func shown(answer capability.ToolAnswer) capability.ToolResult {
	return capability.ToolResult{Body: []byte(answer.Status + " " + answer.Code)}
}

func pass(session *Session, e *entry, w *work, before func(*Call)) string {
	e.call = func(ctx context.Context, _ []byte) capability.ToolResult {
		return shown(e.session.Gate.Pass(ctx, w))
	}
	call := session.Enter("id", "tool", nil)
	if before != nil {
		before(call)
	}
	return string(call.Run().Body)
}

func TestOutcomesAreClassified(t *testing.T) {
	answers := func(status, code string, err error) func(context.Context, capability.ToolAttempt) (capability.ToolAnswer, error) {
		return func(context.Context, capability.ToolAttempt) (capability.ToolAnswer, error) {
			return capability.ToolAnswer{Status: status, Code: code}, err
		}
	}
	for _, c := range []struct {
		name       string
		work       work
		wanted     string
		unresolved bool
	}{
		{"ok", work{effect: true}, "ok ", false},
		{"refused", work{effect: true, run: answers("", "", failure.New(failure.Refused, "no"))}, "refused no", false},
		{"unavailable", work{effect: true, run: answers("", "", failure.New(failure.Unavailable, "away"))}, "unavailable away", false},
		{"unknown", work{effect: true, run: answers("", "", failure.New(failure.Unknown, "lost"))}, "unknown lost", true},
		{"an unknown read", work{run: answers("", "", failure.New(failure.Unknown, "lost"))}, "unknown lost", false},
		{"an unknown answer", work{effect: true, run: answers("unknown", "said", nil)}, "unknown said", true},
		{"an error of no class", work{effect: true, run: answers("", "", errors.New("secret"))}, "unknown " + codeHandler, true},
		{"a panic", work{effect: true, run: func(context.Context, capability.ToolAttempt) (capability.ToolAnswer, error) { panic("secret") }}, "unknown " + codeHandler, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			session, e, _ := started(t)
			if got := pass(session, e, &c.work, nil); got != c.wanted || c.work.finished != 1 {
				t.Fatal(got, c.work.finished)
			}
			session.Answer()
			if got := session.Leave(); got.Unresolved != c.unresolved {
				t.Fatal(got)
			}
		})
	}
}

func TestACancellationBeforeTheWorkRefusesItAndAfterLeavesItUnknown(t *testing.T) {
	session, e, _ := started(t)
	never := &work{effect: true, run: func(context.Context, capability.ToolAttempt) (capability.ToolAnswer, error) {
		t.Error("a cancelled call ran")
		return capability.ToolAnswer{}, nil
	}}
	if got := pass(session, e, never, (*Call).Cancel); got != "refused "+codeAbortedBefore {
		t.Fatal(got)
	}
	var running *Call
	w := &work{effect: true, run: func(ctx context.Context, attempt capability.ToolAttempt) (capability.ToolAnswer, error) {
		running.Cancel()
		<-attempt.Over
		if ctx.Err() != nil {
			t.Error("the work was cancelled with its client")
		}
		return capability.ToolAnswer{Status: "ok"}, nil
	}}
	if got := pass(session, e, w, func(call *Call) { running = call }); got != "unknown "+codeAbortedAfter || !running.Cancelled() {
		t.Fatal(got)
	}
	session.Answer()
	if !session.Leave().Unresolved {
		t.Fatal("the effect was forgotten")
	}
}

func TestAnEffectIsRememberedUnlessItWasRefused(t *testing.T) {
	session, e, _ := started(t)
	send := func(operation string, err error) bool {
		w := &work{effect: true, operation: operation, run: func(context.Context, capability.ToolAttempt) (capability.ToolAnswer, error) {
			return capability.ToolAnswer{Status: "ok"}, err
		}}
		pass(session, e, w, nil)
		return w.resent
	}
	refused := failure.New(failure.Refused, "no")
	if send("a", refused) || send("a", nil) || !send("a", refused) || !send("a", nil) || send("b", nil) {
		t.Fatal("resent is wrong")
	}
	for i := range remembered {
		send("more "+strconv.Itoa(i), nil)
	}
	if send("a", nil) || len(session.sent) != remembered || len(session.order) != remembered {
		t.Fatal("not bounded", len(session.sent), len(session.order))
	}
}

func TestAPanicOfTheToolsIsAProblemAndEndsTheCall(t *testing.T) {
	session, e, _ := started(t)
	e.call = func(context.Context, []byte) capability.ToolResult { panic("secret") }
	if got := session.Enter("id", "tool", nil).Run(); got.Problem != codeHandler {
		t.Fatal(got)
	}
	session.Answer()
	if got := session.Leave(); !got.Verified {
		t.Fatal("the call stayed under way")
	}
}

func TestTheGateRefusesWorkOfNoCall(t *testing.T) {
	session, _, _ := started(t)
	if got := session.Pass(context.Background(), &work{}); got.Status != statusRefused {
		t.Fatal(got)
	}
}
