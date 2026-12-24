package route

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func (w *world) call(r running, request string) (*CallResult, error) {
	return w.service.Call(ctx, CallCommand{r.id, request, sum("call|" + request)})
}

// replay is the continuation that answers every call issued so far.
func replay(thread, name string, calls ...[2]string) turn.Replay {
	request := requestOf(thread, name)
	out := turn.Replay{Key: request.Key, Binding: request.Binding}
	for _, call := range calls {
		out.Calls = append(out.Calls, turn.Echo{ID: call[0], Digest: sum("call|" + call[1])})
		out.Outputs = append(out.Outputs, turn.Echo{ID: call[0], Digest: sum("out|" + call[1])})
	}
	return out
}

func TestCallDrawsOnceForEachRequestOfThePage(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	first, err := w.call(r, "one")
	if err != nil || w.entropy.drawn != 1 {
		t.Fatal(first, err)
	}
	if pending, _ := w.service.Pending(ctx, PendingQuery{r.id}); *pending != (PendingResult{first.CallID, true}) {
		t.Fatal(pending)
	}
	for _, request := range []string{"one", "two"} {
		if _, err := w.call(r, request); !errors.Is(err, turn.CallState) {
			t.Fatal(request, err)
		}
	}
	// The repeat drew nothing; the other request drew and issued nothing.
	if w.entropy.drawn != 2 {
		t.Fatal(w.entropy.drawn)
	}
	if _, err := w.service.Finish(ctx, FinishCommand{r.id, r.round}); err != nil {
		t.Fatal(err)
	}
	answered, err := w.service.Output(ctx, OutputCommand{r.id, replay("t", "a", [2]string{first.CallID, "one"})})
	if err != nil || answered.CallID != first.CallID || answered.Round <= r.round {
		t.Fatal(answered, err)
	}
	// Answered or not, the request was issued: its repeat is no second call.
	if _, err := w.call(r, "one"); !errors.Is(err, turn.CallState) || w.entropy.drawn != 2 {
		t.Fatal("a second call for one request", err)
	}
	if second, err := w.call(r, "two"); err != nil || second.CallID == first.CallID {
		t.Fatal(second, err)
	}
}

// The draw is outside the gate, so another delivery of the same request can be
// issued and even answered meanwhile. What was read before the draw is stale.
func TestCallReadsAgainAfterTheDraw(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	w.at["entropy.draw"] = func() {
		first, err := w.call(r, "one")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.service.Finish(ctx, FinishCommand{r.id, r.round}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.service.Output(ctx, OutputCommand{r.id, replay("t", "a", [2]string{first.CallID, "one"})}); err != nil {
			t.Fatal(err)
		}
	}
	if issued, err := w.call(r, "one"); !errors.Is(err, turn.CallState) {
		t.Fatal("one request was issued twice", issued, err)
	}
}

func TestCallWithoutAnIdentityOrEntropyIssuesNothing(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	for _, command := range []CallCommand{{r.id, "", sum("x")}, {99, "one", sum("x")}, {r.id, "one", "short"}} {
		if _, err := w.service.Call(ctx, command); !errors.Is(err, turn.CallState) {
			t.Fatal(command, err)
		}
	}
	w.entropy.fail = true
	if _, err := w.call(r, "one"); !errors.Is(err, turn.CallState) {
		t.Fatal(err)
	}
	if pending, _ := w.service.Pending(ctx, PendingQuery{r.id}); pending.Pending {
		t.Fatal(pending)
	}
}

func TestOutputWaitsForTheResponseToClose(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	first, _ := w.call(r, "one")
	answer := OutputCommand{r.id, replay("t", "a", [2]string{first.CallID, "one"})}
	open, err := w.service.Output(ctx, answer)
	if !errors.Is(err, turn.ContinuationInvalid) || *open != (OutputResult{Reason: turn.ContinuationInvalid}) {
		t.Fatal(open, err)
	}
	// Another round's end closes nothing.
	w.service.Finish(ctx, FinishCommand{r.id, r.round + 100})
	if _, err := w.service.Output(ctx, answer); !errors.Is(err, turn.ContinuationInvalid) {
		t.Fatal(err)
	}
	w.service.Finish(ctx, FinishCommand{r.id, r.round})
	wrong := answer
	wrong.Replay.Binding = sum("other")
	refused, err := w.service.Output(ctx, wrong)
	if !errors.Is(err, turn.ContinuationInvalid) || refused.Reason != turn.OutputBinding {
		t.Fatal(refused, err)
	}
	accepted, err := w.service.Output(ctx, answer)
	if err != nil || accepted.Host != turn.HostNothing || accepted.Round == 0 {
		t.Fatal("the refusals left the call pending", accepted, err)
	}
	if _, err := w.service.Output(ctx, answer); !errors.Is(err, turn.ContinuationInvalid) {
		t.Fatal("accepted twice", err)
	}
}

// A page can end with its call unanswered; the output then brings the end.
func TestOutputAfterThePageEndedTellsTheHost(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	first, _ := w.call(r, "one")
	if settled := w.settle(r, turn.PageUnknown); settled.Host != turn.HostWaiting || w.clock.armed() != 1 || w.active() != 1 {
		t.Fatal(settled, w.clock.armed())
	}
	w.service.Finish(ctx, FinishCommand{r.id, r.round})
	answered, err := w.service.Output(ctx, OutputCommand{r.id, replay("t", "a", [2]string{first.CallID, "one"})})
	if err != nil || answered.Host != turn.HostFailed || answered.Code != turn.ResultInvalid {
		t.Fatal(answered, err)
	}
	if w.clock.armed() != 0 || w.active() != 0 || len(w.service.turns) != 0 {
		t.Fatal("kept", w.clock.armed())
	}
	if !w.records.has(keyOf("t", "a")) {
		t.Fatal("released an unknown turn")
	}
}
