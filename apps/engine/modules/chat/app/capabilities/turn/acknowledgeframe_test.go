package turn

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestFrameAcknowledgementsReachTheirTurnAndKeepItsErrors(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	var ran []string
	live := &scriptedLive{step: func(_ context.Context, call string) { ran = append(ran, call) }}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	if err := r.Acknowledge(ctx, handle, "result"); err != nil {
		t.Fatal(err)
	}
	if out, err := r.AcknowledgeFrame(ctx, handle, 1); err != nil || out != "taken" {
		t.Fatal(out, err)
	}
	if len(ran) != 2 || ran[0] != "acknowledge" || ran[1] != "frame" {
		t.Fatal(ran)
	}
	live.err = capabilityport.ErrBusy
	if err := r.Acknowledge(ctx, handle, ""); err != live.err {
		t.Fatal(err)
	}
	if out, err := r.AcknowledgeFrame(ctx, handle, 0); out != "" || err != live.err {
		t.Fatal(out, err)
	}
}
