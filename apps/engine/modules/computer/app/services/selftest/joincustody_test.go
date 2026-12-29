package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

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
			_, err := h.v.JoinCustody(context.Background(), JoinCustodyCommand{})
			joined <- err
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
