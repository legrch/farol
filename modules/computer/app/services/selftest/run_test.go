package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

func TestBeginRunAdmitsOneRunAtATime(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	if run.Owner() == nil || run.Operation() != original || run.Workspace() != "work" || run.Context().Err() != nil {
		t.Fatal("run identity")
	}
	if second, err := h.v.BeginRun(context.Background(), BeginRunCommand{OperationID: other, Workspace: "work"}); second != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("second concurrent run admitted")
	}
	if _, err := h.v.AbandonRun(context.Background(), AbandonRunCommand{Run: run}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-run.Released():
	default:
		t.Fatal("abandoned run kept its fence")
	}
	if run.Context().Err() == nil {
		t.Fatal("abandoned run still live")
	}
	if _, err := h.v.AbandonRun(context.Background(), AbandonRunCommand{Run: run}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("abandoned twice")
	}
	if next, err := h.v.BeginRun(context.Background(), BeginRunCommand{OperationID: other, Workspace: "work"}); err != nil || next.Run == nil {
		t.Fatal("run refused after abandonment", err)
	}
}

func TestBeginRunRefusesUnconfiguredOrClosedStaging(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, edit := range map[string]func(*harness) context.Context{
		"lifetime ended": func(h *harness) context.Context { h.configure(true, h.owner, ended); return context.Background() },
		"caller ended":   func(*harness) context.Context { return ended },
		"frozen":         func(h *harness) context.Context { h.l.state.Frozen = true; return context.Background() },
		"reserved":       func(h *harness) context.Context { h.l.state.Reserved = true; return context.Background() },
		"preflight held": func(h *harness) context.Context { h.v.s.preflight = make(chan struct{}); return context.Background() },
		"stage held":     func(h *harness) context.Context { h.v.s.stagePending = true; return context.Background() },
		"existing record": func(h *harness) context.Context {
			h.l.records[original] = &recordDouble{settled: true}
			return context.Background()
		},
		"stage closed": func(h *harness) context.Context {
			_, _ = h.v.CloseStageAdmission(context.Background(), CloseStageAdmissionCommand{})
			return context.Background()
		},
		"unsettled prior": func(h *harness) context.Context {
			h.l.records[other] = &recordDouble{pending: true}
			return context.Background()
		},
	} {
		h := newHarness(t, context.Background())
		ctx := edit(h)
		if run, err := h.v.BeginRun(ctx, BeginRunCommand{OperationID: original, Workspace: "work"}); run != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("run admitted", name)
		}
	}
	h := newHarness(t, context.Background())
	for _, cmd := range []BeginRunCommand{{OperationID: "not an id", Workspace: "work"}, {OperationID: original, Workspace: ""}} {
		if run, err := h.v.BeginRun(context.Background(), cmd); run != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("malformed run admitted", cmd)
		}
	}
}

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

func TestAdmittedRunKeepsItsFence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		h := newHarness(t, context.Background())
		out, err := h.v.BeginRun(ctx, BeginRunCommand{OperationID: original, Workspace: "work"})
		if err != nil {
			t.Fatal(err)
		}
		run := out.Run
		call, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"})
		if err != nil {
			t.Fatal(err)
		}
		h.admit(t, run, original)
		call.End()
		if _, err := h.v.AbandonRun(context.Background(), AbandonRunCommand{Run: run}); !errors.Is(err, ErrUnavailable) {
			t.Fatal("run that admitted its scratch was abandoned")
		}
		cancel()
		synctest.Wait()
		select {
		case <-run.Released():
			t.Fatal("ended run that admitted its scratch released its fence")
		default:
		}
		h.l.With(func(held port.LedgerHeld[*Attempt]) {
			if ownerOf(held, original) != run.Owner() {
				t.Fatal("record does not keep the run")
			}
		})
	})
}

func TestCallEndsWithTheRunAndLeavesItIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		run := h.begin(t)
		call, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"})
		if err != nil {
			t.Fatal(err)
		}
		if again, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"}); again != nil || !errors.Is(err, ErrUnavailable) {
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
		h.l.With(func(held port.LedgerHeld[*Attempt]) {
			if !held.Entry(original).Missing {
				t.Fatal("call admitted a record")
			}
		})
	})
}

func TestCallCopiesEndOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	out, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal(err)
	}
	copied := *out.Call
	copied.End()
	out.End()
	if h.owns(run) || RunFixtureOf(run).Active {
		t.Fatal("ended call left the run active")
	}
	again, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal("run refused a new call after its call ended", err)
	}
	again.End()

	standalone, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{OperationID: other, Workspace: "work"})
	if err == nil {
		t.Fatal("preflight admitted beside a run", standalone)
	}
	h = newHarness(t, context.Background())
	preflight, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal(err)
	}
	copiedPreflight := *preflight.Call
	copiedPreflight.End()
	preflight.End()
	if h.v.s.preflight != nil {
		t.Fatal("preflight kept after its call ended")
	}
}

func TestRunCopiesAreRefused(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	copied := *run
	if out, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: &copied, OperationID: original, Workspace: "work"}); !errors.Is(err, ErrUnavailable) || out != nil {
		t.Fatal("a copied run entered a call", out, err)
	}
	if out, err := h.v.AdmitScratch(context.Background(), AdmitScratchCommand{Run: &copied, OperationID: original, Attempt: NewAttempt("work", mutation.ScratchPath(original), 1)}); !errors.Is(err, ErrUnavailable) || out.Admitted {
		t.Fatal("a copied run admitted scratch", out, err)
	}
	call, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal(err)
	}
	inside := *run
	if !h.owns(run) || h.owns(&copied) || h.owns(&inside) {
		t.Fatal("ownership of the run or a copy")
	}
	call.End()
	if out, err := h.v.AbandonRun(context.Background(), AbandonRunCommand{Run: &copied}); !errors.Is(err, ErrUnavailable) || out != nil {
		t.Fatal("a copied run abandoned the run", out, err)
	}
	if FixtureOf(h.v).Run() != run {
		t.Fatal("the run is no longer current")
	}
	if _, err := h.v.AbandonRun(context.Background(), AbandonRunCommand{Run: run}); err != nil {
		t.Fatal(err)
	}
}
