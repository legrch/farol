package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

func TestRunAbandonsItselfWhenItsLifetimeEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lifetime, end := context.WithCancel(context.Background())
		h := newHarness(t, lifetime)
		run := h.begin(t)
		end()
		synctest.Wait()
		select {
		case <-run.Released():
		default:
			t.Fatal("run outlived the stage lifetime")
		}
	})
}

func TestCallEndsWithTheRunAndLeavesItIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		run := h.begin(t)
		call, err := h.v.beginScratch(context.Background(), run, original, "work")
		if err != nil {
			t.Fatal(err)
		}
		if again, err := h.v.beginScratch(context.Background(), run, original, "work"); again != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("second call entered an active run")
		}
		_, _ = h.v.CloseStageAdmission(context.Background(), CloseStageAdmissionCommand{})
		synctest.Wait()
		if call.Context().Err() == nil {
			t.Fatal("call outlived its run")
		}
		call.End()
		select {
		case <-run.Released():
		default:
			t.Fatal("ended run that admitted nothing kept its fence")
		}
		h.l.With(func(held repo.LedgerHeld[*Attempt]) {
			if !held.Entry(original).Missing {
				t.Fatal("call admitted a record")
			}
		})
	})
}

func TestCallCopiesEndOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	out, err := h.v.beginScratch(context.Background(), run, original, "work")
	if err != nil {
		t.Fatal(err)
	}
	copied := *out
	copied.End()
	out.End()
	if h.owns(run) || RunFixtureOf(run).Active {
		t.Fatal("ended call left the run active")
	}
	again, err := h.v.beginScratch(context.Background(), run, original, "work")
	if err != nil {
		t.Fatal("run refused a new call after its call ended", err)
	}
	again.End()

	standalone, err := h.v.beginScratch(context.Background(), nil, other, "work")
	if err == nil {
		t.Fatal("preflight admitted beside a run", standalone)
	}
	h = newHarness(t, context.Background())
	preflight, err := h.v.beginScratch(context.Background(), nil, original, "work")
	if err != nil {
		t.Fatal(err)
	}
	copiedPreflight := *preflight
	copiedPreflight.End()
	preflight.End()
	if h.v.s.preflight != nil {
		t.Fatal("preflight kept after its call ended")
	}
}
