//go:build darwin || linux

// A chat command has an effect only once a poll of the page was given it. Up to
// then its end is known, and the engine retires and leaves cleanly; from then on
// it is unknown.
package engine

import (
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// endsUnsent requires that the step of a turn that no browser was given is done, and
// that its result says so.
func (p *page) endsUnsent(turn wire.ChatHandle, step string) {
	t := p.e.t
	t.Helper()
	p.done(step)
	result := data[wire.ChatResult](t, "ChatResult", p.e.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: turn.HandleId}, ""))
	if result.Code != "NOT_DISPATCHED" || result.Outcome != "cancelled" || result.Complete {
		t.Fatalf("a turn that no browser was given: %+v", result)
	}
}

// over requires that the next run neither has nor sends the turn, and leaves
// cleanly. After a run that was not retired the desktop starts the next one
// without the capability to retire.
func (fx *fixture) over(t *testing.T, turn wire.ChatHandle) {
	t.Helper()
	retires := fx.before == retired
	next := &page{e: fx.start(t)}
	next.forgets(turn.HandleId, "send-after-restart")
	if next.sends != 0 {
		t.Fatalf("%d sends of the next run", next.sends)
	}
	if !retires {
		next.e.end(t)
		return
	}
	next.e.stop(t)
}

func TestAPageThatAttachesAfterTheDispatchIsGivenIt(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	p := &page{e: fx.start(t)}
	turn := p.creates("late")
	asked := p.dispatch(turn.HandleId, "send")
	time.Sleep(300 * time.Millisecond)
	p.prepares()
	p.verifies()
	serve(p, "send", func(asked wire.BrowserSend) any {
		return wire.BrowserSent{
			Binding:        asked.Binding,
			VerificationId: asked.Verification.EvidenceId,
			Status:         "submitted",
		}
	})
	p.done(asked)
	p.observe(turn.HandleId, "accepted")
	p.observe(turn.HandleId, "answer-delta")
	p.observe(turn.HandleId, "completed")
	result := data[wire.ChatResult](t, "ChatResult", p.e.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: turn.HandleId}, ""))
	p.e.ok("chat.conversation.result.ack", wire.ChatResultAck{
		HandleId: turn.HandleId,
		ResultId: result.ResultId,
	}, "result-ack")
	p.observe(turn.HandleId, "quiescent")
	if p.sends != 1 {
		t.Fatalf("%d sends", p.sends)
	}
	p.e.stop(t)
	fx.over(t, turn)
}

// The page polled once and no more. The turn keeps its whole step, and has then
// ended for good: a page that comes back is not given it.
func TestAPageThatStoppedPollingWasNotGivenTheTurn(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	p := &page{e: fx.start(t)}
	p.idle()
	turn := p.creates("silent")
	p.endsUnsent(turn, p.dispatch(turn.HandleId, "send"))
	asked := p.dispatch(turn.HandleId, "send-again")
	p.idle()
	p.endsUnsent(turn, asked)
	p.e.stop(t)
	fx.over(t, turn)
}

// A turn that was never dispatched has no effect either.
func TestAQueuedTurnDoesNotStandInTheWayOfRetirement(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	p := &page{e: fx.start(t)}
	turn := p.creates("queued")
	p.e.stop(t)
	fx.over(t, turn)
}

// The pipe ends while the turn waits for a poll: its end is written, and the
// engine leaves by itself.
func TestAPipeClosedBeforeTheHandOutLeavesNothingUnknown(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	p := &page{e: fx.start(t)}
	p.idle()
	turn := p.creates("closed")
	p.dispatch(turn.HandleId, "send")
	for until := time.Now().Add(5 * time.Second); !fx.journals(t, `"prepare"`); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the dispatch did not reserve its page")
		}
	}
	p.e.end(t)
	if !fx.journals(t, `"NOT_DISPATCHED"`) {
		t.Error("the end of the turn is not written")
	}
	fx.over(t, turn)
}

// The page was given the turn and did not answer. That stays unknown: a repeat
// asks nothing, the engine does not retire and does not leave cleanly.
func TestAPageThatIsGoneAfterTheHandOutLeavesTheTurnUnknown(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	p := &page{e: fx.start(t)}
	turn := p.creates("given")
	asked := p.dispatch(turn.HandleId, "send")
	p.asks("prepare")
	if got := p.e.outcome(asked); got.Status != "unknown" || value(got.Code) != "owner_outcome_unknown" {
		t.Fatalf("a dispatch the page did not answer: %s %s", got.Status, value(got.Code))
	}
	again := p.dispatch(turn.HandleId, "send-again")
	p.idle()
	if got := p.e.outcome(again); got.Status != "unknown" {
		t.Fatalf("the repeat: %s %s", got.Status, value(got.Code))
	}
	if got := p.e.call("core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-given"}, "retire"); got.Status != "unknown" || value(got.Code) != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatalf("a retirement after it: %s %s", got.Status, value(got.Code))
	}
	p.e.ended = true
	must(t, p.e.input.Close())
	select {
	case <-p.e.exited:
	case <-time.After(answerBound):
		t.Fatal("the engine did not stop")
	}
	if p.e.exit == nil {
		t.Error("the engine left cleanly with an unknown turn")
	}
	if fx.journals(t, `"NOT_DISPATCHED"`) {
		t.Error("a turn the page was given is written as not handed out")
	}
	next := &page{e: fx.start(t)}
	next.forgets(turn.HandleId, "send-after-restart")
	next.e.end(t)
}
