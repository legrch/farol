package route

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Output with no open response breaks the stream for good.
func TestDeliverWithoutAnOpenResponseBreaksTheStream(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	if _, err := w.service.Deliver(ctx, DeliverCommand{r.id, true}); err != nil {
		t.Fatal(err)
	}
	w.service.Finish(ctx, FinishCommand{r.id, r.round})
	if _, err := w.service.Deliver(ctx, DeliverCommand{r.id, true}); !errors.Is(err, turn.StreamInvalid) {
		t.Fatal(err)
	}
	if settled := w.settle(r, turn.PageCompleted); settled.Host != turn.HostFailed || settled.Code != turn.StreamInvalid ||
		!w.records.has(keyOf("t", "a")) || settled.Acknowledge {
		t.Fatal(settled)
	}
	if _, err := w.service.Deliver(ctx, DeliverCommand{r.id, true}); !errors.Is(err, turn.StreamInvalid) {
		t.Fatal("after the end", err)
	}
}

func TestBreakIsPermanent(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	if _, err := w.service.Break(ctx, BreakCommand{r.id}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.service.Deliver(ctx, DeliverCommand{r.id, true}); !errors.Is(err, turn.StreamInvalid) {
		t.Fatal(err)
	}
	if _, err := w.call(r, "one"); !errors.Is(err, turn.StreamInvalid) {
		t.Fatal(err)
	}
}
