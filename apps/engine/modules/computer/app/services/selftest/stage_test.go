package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestBeginStageAdmitsTheOriginalAttemptOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	a := h.admit(t, nil, original)
	out, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: original, Workspace: "work"})
	if err != nil || !a.st.attempted {
		t.Fatal("original attempt refused", err)
	}
	lease := out.Stage
	if again, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: original, Workspace: "work"}); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("stage admitted while one is pending")
	}
	if err := lease.Run(func(context.Context, int, port.Root) error { return nil }); err != nil || h.owner.runs != 1 {
		t.Fatal("stage use failed", err)
	}
	if err := lease.Run(func(context.Context, int, port.Root) error { return nil }); !errors.Is(err, ErrUnavailable) || h.owner.runs != 1 {
		t.Fatal("stage reentered")
	}
	lease.Release()
	lease.Release()
	if h.v.s.stagePending || h.v.s.stageDone != nil {
		t.Fatal("release kept the stage")
	}
	if again, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: original, Workspace: "work"}); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("original attempt staged twice")
	}
}

func TestBeginStageRefusesWhatIsNotTheOriginalAttempt(t *testing.T) {
	for name, edit := range map[string]func(*harness) BeginStageCommand{
		"no record": func(*harness) BeginStageCommand { return BeginStageCommand{OperationID: original} },
		"foreign":   func(*harness) BeginStageCommand { return BeginStageCommand{OperationID: original, Workspace: "other"} },
		"settled": func(h *harness) BeginStageCommand {
			h.l.records[original].pending = false
			return BeginStageCommand{OperationID: original}
		},
		"with a process": func(h *harness) BeginStageCommand {
			h.l.records[original].process = &ledger.Process{}
			return BeginStageCommand{OperationID: original}
		},
		"wrong path": func(h *harness) BeginStageCommand {
			h.l.records[original].attempt.path = "wrong"
			return BeginStageCommand{OperationID: original}
		},
		"unsettled prior": func(h *harness) BeginStageCommand {
			h.l.records[other] = &recordDouble{pending: true}
			return BeginStageCommand{OperationID: original}
		},
		"admission closed": func(h *harness) BeginStageCommand {
			_, _ = h.v.CloseStageAdmission(context.Background(), CloseStageAdmissionCommand{})
			return BeginStageCommand{OperationID: original}
		},
		"stage held": func(h *harness) BeginStageCommand {
			h.v.s.stagePending = true
			return BeginStageCommand{OperationID: original}
		},
		"lifetime ended": func(h *harness) BeginStageCommand {
			ended, cancel := context.WithCancel(context.Background())
			cancel()
			h.configure(true, h.owner, ended)
			return BeginStageCommand{OperationID: original}
		},
	} {
		h := newHarness(t, context.Background())
		if name != "no record" {
			h.admit(t, nil, original)
		}
		cmd := edit(h)
		pending := h.v.s.stagePending
		if lease, err := h.v.BeginStage(context.Background(), cmd); lease != nil || !errors.Is(err, ErrUnavailable) || h.v.s.stagePending != pending {
			t.Fatal("stage admitted", name)
		}
		if r := h.l.records[original]; r != nil && r.attempt != nil && r.attempt.st.attempted {
			t.Fatal("refused stage consumed the original attempt", name)
		}
	}
}

func TestWaitStageJoinsTheHeldStageAndEveryPendingAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		a := h.admit(t, nil, original)
		out, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: original})
		if err != nil {
			t.Fatal(err)
		}
		lease := out.Stage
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
		_, _ = h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Settled: true, Created: true})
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

func TestBeginStageOfARunRequiresItsOwnLiveRun(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	call, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{Run: run, OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal(err)
	}
	h.admit(t, run, original)
	out, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: original, Workspace: "work"})
	if err != nil {
		t.Fatal("run's own attempt refused", err)
	}
	out.Stage.Release()
	call.End()

	h = newHarness(t, context.Background())
	h.begin(t)
	h.l.records[other] = &recordDouble{attempt: h.attempt(other), pending: true}
	if lease, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: other}); lease != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("standalone attempt staged beside a run")
	}
}

func TestStageReleaseJoinsARunningUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		h.admit(t, nil, original)
		entered, release := make(chan struct{}), make(chan struct{})
		h.configure(true, StageOwnerFunc(func(ctx context.Context, use func(context.Context, int, port.Root) error) error {
			close(entered)
			<-release
			return use(ctx, 1, port.Root{})
		}), context.Background())
		out, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: original})
		if err != nil {
			t.Fatal(err)
		}
		lease := out.Stage
		go func() { _ = lease.Run(func(context.Context, int, port.Root) error { return nil }) }()
		<-entered
		lease.Cancel()
		released := make(chan struct{})
		go func() { lease.Release(); close(released) }()
		synctest.Wait()
		select {
		case <-released:
			t.Fatal("release did not join the running use")
		default:
		}
		if !h.v.s.stagePending {
			t.Fatal("cancellation released the stage")
		}
		close(release)
		synctest.Wait()
		select {
		case <-released:
		default:
			t.Fatal("release never finished")
		}
		if h.v.s.stagePending {
			t.Fatal("stage kept after release")
		}
	})
}

func TestStageCopiesShareOneLease(t *testing.T) {
	h := newHarness(t, context.Background())
	h.admit(t, nil, original)
	out, err := h.v.BeginStage(context.Background(), BeginStageCommand{OperationID: original})
	if err != nil {
		t.Fatal(err)
	}
	copied := *out.Stage
	use := func(context.Context, int, port.Root) error { return nil }
	if err := out.Stage.Run(use); err != nil {
		t.Fatal(err)
	}
	if err := copied.Run(use); !errors.Is(err, ErrUnavailable) || h.owner.runs != 1 {
		t.Fatal("a copy ran the lease again", err, h.owner.runs)
	}
	copied.Release()
	out.Stage.Release()
	if h.v.s.stagePending || h.v.s.stageDone != nil {
		t.Fatal("stage kept after release")
	}
}

func TestStopAdmissionClosesTheStageBeforeItSignalsTheParent(t *testing.T) {
	h := newHarness(t, context.Background())
	stageClosedAtCancel := false
	if !h.parentBegin("parent", func() { stageClosedAtCancel = h.v.s.stageClosed }) {
		t.Fatal("parent refused")
	}
	if _, err := h.v.StopAdmission(context.Background(), StopAdmissionCommand{}); err != nil {
		t.Fatal(err)
	}
	if !h.v.s.stageClosed || !stageClosedAtCancel {
		t.Fatal("parent signalled before stage admission closed", h.v.s.stageClosed, stageClosedAtCancel)
	}
	if h.parentBegin("next", func() {}) {
		t.Fatal("parent admitted after the stop")
	}
}
