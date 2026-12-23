package route

import (
	"errors"
	"fmt"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Close ends a Stop that is out, tells the open host sides and writes the
// Cancel's unknown result before it returns.
func TestSealWhileAStopIsOutDoesNotWaitForTheDesktop(t *testing.T) {
	h := newHarness(t)
	got, epoch := h.sent("t", "a")
	answered := make(chan string, 1)
	go func() { answered <- h.call("cancel", `{"thread":"t","epoch":"`+epoch+`"}`) }()
	asked := h.stop()
	if err := h.turns.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-answered; got != `{"stop":"outcome_unknown"}` {
		t.Fatal(got)
	}
	h.ran("begin t,launch t,cancel t,cancelled t 2")
	h.expect("stopped", stopped(asked.Request, "cancelled"), "unavailable route_turn_closed")
	// The end and the Cancel's write are told by two goroutines, in either order.
	first := decode[wire.ChatRouteNext](h, "next", `{}`)
	second := decode[wire.ChatRouteNext](h, "next", `{}`)
	if first.Ended == nil {
		first, second = second, first
	}
	want := wire.ChatRouteEnded{Turn: got.Turn, Round: got.Round, Code: "FAROL_PROVIDER_CLOSED"}
	if first.Ended == nil || *first.Ended != want || second.Changed == nil {
		t.Fatal(first, second)
	}
}

// The desktop joins its poll before it closes the pipe, so a sealed launch must
// not leave one waiting.
func TestSealAnswersThePollThatIsOutAndEveryLaterOne(t *testing.T) {
	h := newHarness(t)
	h.turns.queue.pollWait = time.Hour
	polled := make(chan string, 1)
	go func() { polled <- h.call("next", `{}`) }()
	if err := h.turns.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	for _, got := range []string{<-polled, h.call("next", `{}`)} {
		if got != `{}` {
			t.Fatal(got)
		}
	}
}

func TestSealWithoutAService(t *testing.T) {
	for _, turns := range []*Turns{nil, New(nil, NewQueue(), nil)} {
		if err := turns.Seal(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// A handler that was admitted and has not returned keeps the close open. New
// mutations are refused from the first Seal on; reads are served.
func TestSealWaitsForAdmittedHandlersAndRefusesNewOnes(t *testing.T) {
	h := newHarness(t)
	got := decode[wire.ChatRouteReceived](h, "receive", receive("t", "a"))
	held := make(chan struct{})
	h.records.mu.Lock()
	h.records.held = held
	h.records.mu.Unlock()
	answered := make(chan string, 1)
	go func() {
		answered <- h.call("admit", fmt.Sprintf(`{"turn":%q,"intent":%q}`, got.Turn, digest("intent")))
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.turns.admitted.mu.Lock()
		running := h.turns.admitted.running
		h.turns.admitted.mu.Unlock()
		if running == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not admitted")
		}
		time.Sleep(time.Millisecond)
	}
	h.turns.closeWait = 20 * time.Millisecond
	if err := h.turns.Seal(ctx); !errors.Is(err, ErrOpen) {
		t.Fatal(err)
	}
	h.expect("receive", receive("u", "a"), "unavailable route_turn_closed")
	h.expect("inspect", `{"thread":"u"}`, `{"held":false,"epoch":"0","active":0}`)
	h.turns.closeWait = 5 * time.Second
	close(held)
	if err := h.turns.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-answered; got != "refused FAROL_PROVIDER_CLOSED" {
		t.Fatal(got)
	}
}

// A task call that outlasted its handler keeps the close open too.
func TestSealWaitsForTheTaskCalls(t *testing.T) {
	h := newHarness(t)
	h.calls.held = make(chan struct{})
	h.turns.closeWait = 20 * time.Millisecond
	if err := h.turns.Seal(ctx); !errors.Is(err, ErrOpen) {
		t.Fatal(err)
	}
	h.turns.closeWait = 5 * time.Second
	close(h.calls.held)
	if err := h.turns.Seal(ctx); err != nil {
		t.Fatal(err)
	}
}

// The close step seals first, runs what follows also after an unconfirmed seal,
// and waits for neither longer than its bound.
func TestClosingRunsTheNextStepAfterTheSealAndBoundsBoth(t *testing.T) {
	h := newHarness(t)
	h.turns.closeWait = 20 * time.Millisecond
	sealed := func() error {
		h.expect("receive", receive("u", "a"), "unavailable route_turn_closed")
		return nil
	}
	if err := h.turns.Closing(sealed)(); err != nil {
		t.Fatal(err)
	}
	stuck := make(chan struct{})
	defer close(stuck)
	if err := h.turns.Closing(func() error { <-stuck; return nil })(); !errors.Is(err, ErrOpen) {
		t.Fatal(err)
	}
	h.calls.held = make(chan struct{})
	defer func() {
		close(h.calls.held)
		h.turns.closeWait = 5 * time.Second
	}()
	ran := false
	if err := h.turns.Closing(func() error { ran = true; return nil })(); !errors.Is(err, ErrOpen) || !ran {
		t.Fatal(err, ran)
	}
	failed := errors.New("next failed")
	if err := (*Turns)(nil).Closing(func() error { return failed })(); !errors.Is(err, failed) {
		t.Fatal(err)
	}
}
