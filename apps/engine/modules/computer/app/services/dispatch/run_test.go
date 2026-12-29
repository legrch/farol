package dispatch

import (
	"context"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// work is one call: its answers are the status and the code.
type work struct {
	effect    bool
	operation string
	run       func(context.Context, capability.ToolAttempt) *document.Object
	finished  int
	resent    bool
}

func (w *work) Effect() capability.ToolEffect {
	return capability.ToolEffect{Effect: w.effect, Changes: w.effect, Family: "family", OperationID: w.operation}
}

func (w *work) Run(ctx context.Context, attempt capability.ToolAttempt) *document.Object {
	if w.run == nil {
		return said("ok", "")
	}
	return w.run(ctx, attempt)
}

func (w *work) Fail(_ capability.ToolAttempt, status, code string) *document.Object {
	return said(status, code)
}

func said(status, code string) *document.Object {
	return document.New(document.Pair{Key: "status", Value: status}, document.Pair{Key: "code", Value: code})
}

func (w *work) Finish(_ context.Context, attempt capability.ToolAttempt, answer *document.Object) *document.Object {
	w.finished++
	w.resent = attempt.Resent
	return answer
}

func shown(answer *document.Object) []byte {
	return []byte(answer.Text("status") + " " + answer.Text("code"))
}

// run gives the result of a call that reached the tools.
func run(call *Call) string {
	result, err := call.Run()
	if err != nil {
		return err.Error()
	}
	return string(result)
}

func pass(session *Session, e *entry, w *work, before func(*Call)) string {
	e.call = func(ctx context.Context, _ []byte) []byte {
		return shown(e.session.Gate.Pass(ctx, w))
	}
	call := session.Enter("tool", nil)
	if before != nil {
		before(call)
	}
	return run(call)
}

func TestOutcomesAreClassified(t *testing.T) {
	answers := func(status, code string) func(context.Context, capability.ToolAttempt) *document.Object {
		return func(context.Context, capability.ToolAttempt) *document.Object { return said(status, code) }
	}
	for _, c := range []struct {
		name       string
		work       work
		wanted     string
		unresolved bool
	}{
		{"ok", work{effect: true}, "ok ", false},
		{"refused", work{effect: true, run: answers("refused", "no")}, "refused no", false},
		{"unavailable", work{effect: true, run: answers("unavailable", "away")}, "unavailable away", false},
		{"unknown", work{effect: true, run: answers("unknown", "lost")}, "unknown lost", true},
		{"an unknown read", work{run: answers("unknown", "lost")}, "unknown lost", false},
		{"a panic", work{effect: true, run: func(context.Context, capability.ToolAttempt) *document.Object { panic("secret") }}, "unknown " + codeHandler, true},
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
	never := &work{effect: true, run: func(context.Context, capability.ToolAttempt) *document.Object {
		t.Error("a cancelled call ran")
		return said("ok", "")
	}}
	if got := pass(session, e, never, (*Call).Cancel); got != "refused "+capability.CodeUnstarted {
		t.Fatal(got)
	}
	var running *Call
	w := &work{effect: true, run: func(ctx context.Context, attempt capability.ToolAttempt) *document.Object {
		running.Cancel()
		<-attempt.Over
		if ctx.Err() != nil {
			t.Error("the work was cancelled with its client")
		}
		return said("ok", "")
	}}
	if got := pass(session, e, w, func(call *Call) { running = call }); got != "unknown "+codeAborted || !running.Cancelled() {
		t.Fatal(got)
	}
	session.Answer()
	if !session.Leave().Unresolved {
		t.Fatal("the effect was forgotten")
	}
}

func TestAnEffectIsRememberedUnlessItWasRefused(t *testing.T) {
	session, e, _ := started(t)
	send := func(operation, status string) bool {
		w := &work{effect: true, operation: operation, run: func(context.Context, capability.ToolAttempt) *document.Object {
			return said(status, "")
		}}
		pass(session, e, w, nil)
		return w.resent
	}
	if send("a", "refused") || send("a", "ok") || !send("a", "refused") || !send("a", "ok") || send("b", "ok") {
		t.Fatal("resent is wrong")
	}
	for i := range remembered {
		send("more "+strconv.Itoa(i), "ok")
	}
	if send("a", "ok") || len(session.sent) != remembered || len(session.order) != remembered {
		t.Fatal("not bounded", len(session.sent), len(session.order))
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
		e.session.Gate.Pass(ctx, &work{effect: true, run: func(context.Context, capability.ToolAttempt) *document.Object { return said("ok", "") }})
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

func TestTheGateRefusesWorkOfNoCall(t *testing.T) {
	_, e, _ := started(t)
	if got := e.session.Gate.Pass(context.Background(), &work{}); got.Text("status") != statusRefused {
		t.Fatal(got)
	}
}
