package selftest

import (
	"context"
	"testing"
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
