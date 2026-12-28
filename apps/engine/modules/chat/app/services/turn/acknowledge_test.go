package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// An acknowledgement that failed, also one that was held off, stays unknown.
func TestAcknowledgementsReachTheirTurnAndKeepItsErrors(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	var ran []string
	live := &scriptedLive{step: func(_ context.Context, call string) { ran = append(ran, call) }}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	if _, err := r.Acknowledge(ctx, AcknowledgeCommand{Handle: handle, ResultID: "result"}); err != nil {
		t.Fatal(err)
	}
	if out, err := r.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{Handle: handle, Sequence: 1}); err != nil || out.Status != "taken" {
		t.Fatal(out, err)
	}
	if len(ran) != 2 || ran[0] != "acknowledge" || ran[1] != "frame" {
		t.Fatal(ran)
	}
	live.err = capability.ErrBusy
	if out, err := r.Acknowledge(ctx, AcknowledgeCommand{Handle: handle}); out != nil || err != live.err {
		t.Fatal(out, err)
	}
	if out, err := r.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{Handle: handle}); out != nil || err != live.err {
		t.Fatal(out, err)
	}
}
