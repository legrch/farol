package selftest

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestWaitStageJoinsTheHeldStageAndEveryPendingAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		a := h.admit(t, nil, original)
		out, err := Reserve(context.Background(), h.v, original, "")
		if err != nil {
			t.Fatal(err)
		}
		lease := out
		_, _ = h.v.CloseStageAdmission(context.Background(), CloseStageAdmissionCommand{})
		waited := make(chan struct{})
		go func() { _, _ = h.v.WaitStage(context.Background(), WaitStageCommand{}); close(waited) }()
		synctest.Wait()
		lease.Release()
		synctest.Wait()
		select {
		case <-waited:
			t.Fatal("wait returned before the pending attempt ended")
		default:
		}
		_ = h.v.finishScratch(original, scratchEnd{settled: true, created: true})
		synctest.Wait()
		select {
		case <-waited:
		default:
			t.Fatal("wait did not join the attempt")
		}
		if !a.st.created {
			t.Fatal("creation not kept")
		}
	})
}
