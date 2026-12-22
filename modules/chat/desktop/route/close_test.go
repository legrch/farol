package route

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

// Close ends a Stop that is out, tells the open host sides and writes the
// Cancel's unknown result before it returns.
func TestSealWhileAStopIsOutDoesNotWaitForTheDesktop(t *testing.T) {
	h := newHarness(t)
	got, epoch := h.sent("t", "a")
	answered := make(chan string, 1)
	go func() { answered <- h.call("cancel", `{"thread":"t","epoch":"`+epoch+`"}`) }()
	asked := h.stop()
	if err := Seal(ctx, h.adapter.service); err != nil {
		t.Fatal(err)
	}
	if got := <-answered; got != `{"stop":"outcome_unknown"}` {
		t.Fatal(got)
	}
	h.ran("begin t,launch t,cancel t,cancelled t 2")
	h.expect("stopped", stopped(asked.Request, "cancelled"), "refused route_stop_unknown")
	next := decode[wire.ChatRouteNext](h, "next", `{}`)
	want := wire.ChatRouteEnded{Turn: got.Turn, Round: got.Round, Code: "FAROL_PROVIDER_CLOSED"}
	if next.Ended == nil || *next.Ended != want {
		t.Fatal(next.Ended)
	}
}

func TestSealWithoutAServiceAndWithAGivenUpCaller(t *testing.T) {
	if err := Seal(ctx, nil); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	// Nothing is out, so the close may or may not be proven to a caller that
	// has given up; it is never claimed without proof.
	if err := Seal(gone, h.adapter.service); err != nil && !errors.Is(err, ErrOpen) {
		t.Fatal(err)
	}
	h.expect("receive", receive("t", "a"), "refused "+string(turn.ProviderClosed))
}
