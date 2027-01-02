package dispatch

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestOutcomesAreClassified(t *testing.T) {
	answers := func(status, code string) func(context.Context, capabilityport.ToolAttempt) *document.Object {
		return func(context.Context, capabilityport.ToolAttempt) *document.Object { return said(status, code) }
	}
	for _, c := range []struct {
		name       string
		work       work
		wanted     string
		unresolved bool
	}{
		{"ok", work{effect: true}, "ok ", false},
		{"refused", work{
			effect: true,
			run:    answers("refused", "no"),
		}, "refused no", false},
		{"unavailable", work{
			effect: true,
			run:    answers("unavailable", "away"),
		}, "unavailable away", false},
		{"unknown", work{
			effect: true,
			run:    answers("unknown", "lost"),
		}, "unknown lost", true},
		{"an unknown read", work{run: answers("unknown", "lost")}, "unknown lost", false},
		{"a panic", work{
			effect: true,
			run:    func(context.Context, capabilityport.ToolAttempt) *document.Object { panic("secret") },
		}, "unknown " + codeHandler, true},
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
	never := &work{
		effect: true,
		run: func(context.Context, capabilityport.ToolAttempt) *document.Object {
			t.Error("a cancelled call ran")
			return said("ok", "")
		},
	}
	if got := pass(session, e, never, (*Call).Cancel); got != "refused "+capabilityport.CodeUnstarted {
		t.Fatal(got)
	}
	var running *Call
	w := &work{
		effect: true,
		run: func(ctx context.Context, attempt capabilityport.ToolAttempt) *document.Object {
			running.Cancel()
			<-attempt.Over
			if ctx.Err() != nil {
				t.Error("the work was cancelled with its client")
			}
			return said("ok", "")
		},
	}
	if got := pass(session, e, w, func(call *Call) { running = call }); got != "unknown "+codeAborted || !running.Cancelled() {
		t.Fatal(got)
	}
	session.Answer()
	if !session.Leave().Unresolved {
		t.Fatal("the effect was forgotten")
	}
}

func TestTheGateRefusesWorkOfNoCall(t *testing.T) {
	_, e, _ := started(t)
	if got := e.session.Gate.Pass(context.Background(), &work{}); got.Text("status") != statusRefused {
		t.Fatal(got)
	}
}
