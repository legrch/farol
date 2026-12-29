package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
)

func TestReserveAdmitsTheOriginalAttemptOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	a := h.admit(t, nil, original)
	out, err := Reserve(context.Background(), h.v, original, "work")
	if err != nil || !a.st.attempted {
		t.Fatal("original attempt refused", err)
	}
	lease := out
	if again, err := Reserve(context.Background(), h.v, original, "work"); again != nil || !errors.Is(err, ErrUnavailable) {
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
	if again, err := Reserve(context.Background(), h.v, original, "work"); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("original attempt staged twice")
	}
}

func TestReserveOfARunRequiresItsOwnLiveRun(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.begin(t)
	call, err := h.v.beginScratch(context.Background(), run, original, "work")
	if err != nil {
		t.Fatal(err)
	}
	h.admit(t, run, original)
	out, err := Reserve(context.Background(), h.v, original, "work")
	if err != nil {
		t.Fatal("run's own attempt refused", err)
	}
	out.Release()
	call.End()

	h = newHarness(t, context.Background())
	h.begin(t)
	h.l.records[other] = &recordDouble{attempt: h.attempt(other), pending: true}
	if lease, err := Reserve(context.Background(), h.v, other, ""); lease != nil || !errors.Is(err, ErrUnavailable) {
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
		out, err := Reserve(context.Background(), h.v, original, "")
		if err != nil {
			t.Fatal(err)
		}
		lease := out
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
	out, err := Reserve(context.Background(), h.v, original, "")
	if err != nil {
		t.Fatal(err)
	}
	copied := *out
	use := func(context.Context, int, port.Root) error { return nil }
	if err := out.Run(use); err != nil {
		t.Fatal(err)
	}
	if err := copied.Run(use); !errors.Is(err, ErrUnavailable) || h.owner.runs != 1 {
		t.Fatal("a copy ran the lease again", err, h.owner.runs)
	}
	copied.Release()
	out.Release()
	if h.v.s.stagePending || h.v.s.stageDone != nil {
		t.Fatal("stage kept after release")
	}
}

func TestReserveRefusesAnEndedCallAndAMissingGate(t *testing.T) {
	h := newHarness(t, context.Background())
	a := h.admit(t, nil, original)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"ended": ended, "missing": nil} {
		if lease, err := Reserve(ctx, h.v, original, "work"); lease != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("stage admitted for a call", name)
		}
	}
	h.v.gate = func() Gate { return nil }
	if lease, err := Reserve(context.Background(), h.v, original, "work"); lease != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("stage admitted without a gate")
	}
	if a.st.attempted || h.v.s.stagePending {
		t.Fatal("a refused reservation consumed the attempt")
	}
}
