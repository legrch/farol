package route

import (
	"fmt"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// stop polls until the Stop of the thread is handed out.
func (h *harness) stop() wire.ChatRouteStop {
	h.t.Helper()
	next := decode[wire.ChatRouteNext](h, "next", `{}`)
	if next.Stop == nil || next.Ended != nil {
		h.t.Fatal(next)
	}
	return *next.Stop
}

func stopped(request, evidence string) string {
	return fmt.Sprintf(`{"request":%q,"evidence":%q}`, request, evidence)
}

func TestCancelAsksTheDesktopAndAnswersWhatTheServiceDecides(t *testing.T) {
	h := newHarness(t)
	_, epoch := h.sent("t", "a")
	answered := make(chan string, 1)
	go func() { answered <- h.call("cancel", fmt.Sprintf(`{"thread":"t","epoch":%q}`, epoch)) }()
	asked := h.stop()
	if asked.Thread != "t" || asked.Epoch != epoch {
		t.Fatal(asked)
	}
	h.expect("stopped", stopped(asked.Request, "cancelled"), `{}`)
	if got := <-answered; got != `{"stop":"cancelled"}` {
		t.Fatal(got)
	}
	h.ran("begin t,launch t,cancel t,cancelled t 3")
	h.expect("stopped", stopped(asked.Request, "cancelled"), "refused route_stop_unknown")
}

// A cancel does not outlast its wait; the Stop goes on, its answer is still
// written to the task and that write is announced.
func TestACancelThatOutwaitsItsStopIsUnknownAndTheStopGoesOn(t *testing.T) {
	h := newHarness(t)
	_, epoch := h.sent("t", "a")
	h.turns.cancelWait = 20 * time.Millisecond
	h.expect("cancel", fmt.Sprintf(`{"thread":"t","epoch":%q}`, epoch), `{"stop":"outcome_unknown"}`)
	h.ran("begin t,launch t,cancel t")
	asked := h.stop()
	h.expect("stopped", stopped(asked.Request, "cancelled"), `{}`)
	h.ran("begin t,launch t,cancel t,cancelled t 3")
	h.expect("next", `{}`, `{"changed":true}`)
}

func TestCancelOfNothingRunningAsksNobody(t *testing.T) {
	h := newHarness(t)
	h.expect("cancel", `{"thread":"t","epoch":"1"}`, `{"stop":"page_changed"}`)
}
