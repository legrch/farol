package selftest

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestStopParentCancelsOnlyTheLiveParentAndClosesAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		cancels := 0
		if !h.parentBegin("parent", func() { cancels++ }) {
			t.Fatal("parent refused")
		}
		_, _ = h.v.StopParent(context.Background(), StopParentCommand{})
		if cancels != 1 || h.marker(context.Background(), func() { t.Fatal("marker after stop") }) {
			t.Fatal("stop did not cancel and close", cancels)
		}
		joined := make(chan struct{})
		go func() { _, _ = h.v.WaitParent(context.Background(), WaitParentCommand{}); close(joined) }()
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("wait returned before the parent finished")
		default:
		}
		_, _ = h.v.FinishParent(context.Background(), FinishParentCommand{})
		synctest.Wait()
		select {
		case <-joined:
		default:
			t.Fatal("wait did not join")
		}
		if h.parentBegin("next", func() {}) || h.v.s.Parent() != "settled" {
			t.Fatal("parent admitted after stop")
		}
	})
}
