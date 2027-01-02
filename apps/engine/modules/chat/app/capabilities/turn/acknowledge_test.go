package turn

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// An acknowledgement that failed, also one that was held off, stays unknown.
func TestAcknowledgementsReachTheirTurnAndKeepItsErrors(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	var ran []string
	live := &scriptedLive{step: func(_ context.Context, call string) { ran = append(ran, call) }}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	if err := r.Acknowledge(ctx, capabilityport.AcknowledgeParams{
		Handle:   handle,
		ResultID: "result",
	}); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 1 || ran[0] != "acknowledge" {
		t.Fatal(ran)
	}
	live.err = capabilityport.ErrBusy
	if err := r.Acknowledge(ctx, capabilityport.AcknowledgeParams{
		Handle:   handle,
		ResultID: "",
	}); err != live.err {
		t.Fatal(err)
	}
}
