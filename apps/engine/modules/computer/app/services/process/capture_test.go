package process

import (
	"bytes"
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestOwnedTerminalCancelUnknownAndLateCancellationRefuse(t *testing.T) {
	for _, fault := range []string{"cancel-pending", "cancel-unknown", "cancel-failure", "cancel-handle", "context-before", "context-last-page", "pending-start"} {
		t.Run(fault, func(t *testing.T) {
			f := newOwnedFixture(t, bytes.Repeat([]byte("x"), windowBytes+1), nil, true)
			completeOwned(t, f)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "cancel-pending":
				f.s.cancelAttempted = true
			case "cancel-unknown":
				f.s.cancelAttempted = true
				f.s.cancellation = &client.CancelReceipt{Handle: "owned-child", Status: processdomain.CancelStatusUnknown}
			case "cancel-failure":
				f.s.cancelAttempted, f.s.cancelFailure = true, fail("PROCESS_CANCEL_UNKNOWN", true)
			case "cancel-handle":
				f.s.cancelAttempted = true
				f.s.cancellation = &client.CancelReceipt{Handle: "other-child", Status: processdomain.CancelStatusRequested}
			case "context-before":
				cancel()
			case "context-last-page":
				f.child.mutate = func(page int, _ *Observation) {
					if page == 2 {
						cancel()
					}
				}
			case "pending-start":
				f.s.pending = true
			}
			if out, err := f.s.captureOwnedTerminal(ctx, captureOwnedTerminalCommand{}); out != nil || err == nil || f.s.terminal || f.child.cancels != 0 {
				t.Fatal("pending/uncertain cancellation or late context escaped", err)
			}
			wantReads := 0
			if fault == "context-last-page" {
				wantReads = 2
			}
			if f.child.reads != wantReads {
				t.Fatal("fenced capture still read child")
			}
		})
	}
}
