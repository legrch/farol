package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestRetirementClosesTheParentAndSaysWhetherItIsIdle(t *testing.T) {
	ctx := context.Background()
	idle := newHarness(t, ctx)
	if got, err := (Retirement{idle.v}).CloseParent(ctx); !got || err != nil || idle.parentBegin("late", func() {}) {
		t.Fatal("an idle parent", got, err)
	}
	live := newHarness(t, ctx)
	if !live.parentBegin("parent", func() {}) {
		t.Fatal("parent refused")
	}
	if got, err := (Retirement{live.v}).CloseParent(ctx); got || err != nil {
		t.Fatal("a live parent", got, err)
	}
	_, _ = live.v.FinishParent(ctx, FinishParentCommand{Uncertain: true})
	if got, err := (Retirement{live.v}).CloseParent(ctx); got || err != nil {
		t.Fatal("a parent of an unknown end", got, err)
	}
}

func TestRetirementJoinsAnIdleServiceInCloseOrder(t *testing.T) {
	r := Retirement{newHarness(t, t.Context()).v}
	if err := r.StopSelfTest(); err != nil {
		t.Fatal(err)
	}
	if err := r.JoinSelfTest(); err != nil {
		t.Fatal(err)
	}
	if err := r.JoinCollectors(); err != nil {
		t.Fatal(err)
	}
}

func TestStopAdmissionClosesTheStageBeforeItSignalsTheParent(t *testing.T) {
	h := newHarness(t, context.Background())
	stageClosedAtCancel := false
	if !h.parentBegin("parent", func() { stageClosedAtCancel = h.v.s.stageClosed }) {
		t.Fatal("parent refused")
	}
	h.v.stopAdmission(context.Background())
	if !h.v.s.stageClosed || !stageClosedAtCancel {
		t.Fatal("parent signalled before stage admission closed", h.v.s.stageClosed, stageClosedAtCancel)
	}
	if h.parentBegin("next", func() {}) {
		t.Fatal("parent admitted after the stop")
	}
}

// The stage is joined first, then the parent, and custody closes only after
// both. A failed close is the operation's error.
func TestJoinCustodyJoinsTheStageThenTheParentThenClosesCustody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		run := h.begin(t)
		var log []string
		failure := errors.New("close unconfirmed")
		EditRun(run, func(f *RunFixture) { f.ScratchCustody = failingCustody{custodyDouble{"directory", &log}, failure} })
		stage := make(chan struct{})
		h.v.s.stageDone = stage
		if !h.parentBegin("parent", func() {}) {
			t.Fatal("parent refused")
		}
		parent := h.v.s.parent
		joined := make(chan error, 1)
		go func() {
			joined <- h.v.joinCustody(context.Background())
		}()
		held := func(step string) {
			t.Helper()
			synctest.Wait()
			select {
			case <-joined:
				t.Fatal("returned during the " + step)
			default:
			}
			if len(log) != 0 {
				t.Fatal("custody closed during the "+step, log)
			}
		}
		held("stage join")
		close(stage)
		held("parent wait")
		if !parent.active {
			t.Fatal("parent ended on its own")
		}
		_, _ = h.v.FinishParent(context.Background(), FinishParentCommand{})
		synctest.Wait()
		if err := <-joined; !errors.Is(err, failure) || len(log) != 1 {
			t.Fatal("custody", err, log)
		}
	})
}

type failingCustody struct {
	custodyDouble
	err error
}

func (c failingCustody) Close() error {
	_ = c.custodyDouble.Close()
	return c.err
}
