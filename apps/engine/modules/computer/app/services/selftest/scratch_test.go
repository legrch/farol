package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestBeginScratchHoldsTheStandalonePreflight(t *testing.T) {
	h := newHarness(t, context.Background())
	call, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{OperationID: original, Workspace: "work"})
	if err != nil || h.v.s.preflight == nil {
		t.Fatal("preflight refused", err)
	}
	if again, err := h.v.BeginScratch(context.Background(), BeginScratchCommand{OperationID: other, Workspace: "work"}); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("second preflight admitted")
	}
	if run, err := h.v.BeginRun(context.Background(), BeginRunCommand{OperationID: other, Workspace: "work"}); run != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("run admitted beside a preflight")
	}
	call.End()
	if h.v.s.preflight != nil || call.Context().Err() == nil {
		t.Fatal("preflight kept after its call")
	}
}

func TestScratchReservedByRecoveryOrALaterRun(t *testing.T) {
	h := newHarness(t, context.Background())
	reserved := func(run *Run) bool {
		out, err := h.v.ScratchReserved(context.Background(), ScratchReservedQuery{Run: run})
		if err != nil {
			t.Fatal(err)
		}
		return out.Reserved
	}
	if reserved(nil) {
		t.Fatal("nothing reserved")
	}
	run := h.begin(t)
	if !reserved(nil) || reserved(run) {
		t.Fatal("a run reserves only standalone creations")
	}
	h.l.state.Reserved = true
	if !reserved(run) {
		t.Fatal("recovery reservation ignored")
	}
}

func TestAdmitScratchRefusesEveryExclusionAndClaimsOutsideTheGate(t *testing.T) {
	h := newHarness(t, context.Background())
	h.admit(t, nil, original)
	if h.l.claimUnderGate || len(h.l.claims) != 1 {
		t.Fatal("claim under the ledger gate", h.l.claims)
	}
	for name, edit := range map[string]func(*harness) *Run{
		"existing":     func(h *harness) *Run { h.admit(t, nil, other); return nil },
		"frozen":       func(h *harness) *Run { h.l.state.Frozen = true; return nil },
		"reserved":     func(h *harness) *Run { h.l.state.Reserved = true; return nil },
		"stage held":   func(h *harness) *Run { h.v.s.stagePending = true; return nil },
		"stage closed": func(h *harness) *Run { h.v.s.stageClosed = true; return nil },
		"no staging":   func(h *harness) *Run { h.configure(false, h.owner, context.Background()); return nil },
		"prior":        func(h *harness) *Run { h.l.records[original] = &recordDouble{pending: true}; return nil },
		"run beside":   func(h *harness) *Run { h.begin(t); return nil },
		"not the run's operation": func(h *harness) *Run {
			return h.begin(t)
		},
		"ceiling": func(h *harness) *Run {
			for i := 0; i < ledger.Capacity; i++ {
				h.l.records[string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))] = &recordDouble{settled: true}
			}
			return nil
		},
	} {
		h := newHarness(t, context.Background())
		run := edit(h)
		claims := len(h.l.claims)
		out, err := h.v.AdmitScratch(context.Background(), AdmitScratchCommand{Run: run, OperationID: other, Attempt: h.attempt(other)})
		if out.Admitted || !errors.Is(err, ErrUnavailable) || len(h.l.claims) != claims {
			t.Fatal("refusal admitted or claimed", name, err)
		}
	}
	if out, err := h.v.AdmitScratch(context.Background(), AdmitScratchCommand{OperationID: other}); out.Admitted || !errors.Is(err, ErrUnavailable) {
		t.Fatal("admission without an attempt")
	}
}

func TestReadScratchReadsOnlyTheExactCreation(t *testing.T) {
	h := newHarness(t, context.Background())
	read := func(workspace string, generation uint64) *ReadScratchResult {
		out, err := h.v.ReadScratch(context.Background(), ReadScratchQuery{OperationID: original, Workspace: workspace, Generation: generation})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := read("work", 1); got.Read != ScratchAbsent {
		t.Fatal("absent record read", got)
	}
	a := h.admit(t, nil, original)
	if a.Workspace() != "work" || a.Path() != mutation.ScratchPath(original) || a.Generation() != 1 {
		t.Fatal("attempt identity")
	}
	if got := read("other", 1); got.Read != ScratchCrossed {
		t.Fatal("foreign workspace read", got)
	}
	if got := read("work", 2); got.Read != ScratchCrossed {
		t.Fatal("other generation read", got)
	}
	if got := read("work", 1); got.Read != ScratchPending {
		t.Fatal("pending attempt read as ended", got)
	}
	failure, engine := errors.New("uncertain"), &struct{}{}
	_, _ = h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Engine: engine, Failure: failure})
	if got := read("work", 1); got.Read != ScratchEnded || got.Engine != engine || got.Failure != failure {
		t.Fatal("ended attempt", got)
	}
	select {
	case <-a.st.done:
	default:
		t.Fatal("finish kept the attempt pending")
	}
}

func TestFinishScratchEndsOnlyAPendingAttemptOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	if out, err := h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Settled: true}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("missing attempt finished")
	}
	a := h.admit(t, nil, original)
	unknown, engine := errors.New("outcome unknown"), &struct{}{}
	if _, err := h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Engine: engine, Failure: unknown}); err != nil {
		t.Fatal(err)
	}
	if out, err := h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Engine: &struct{}{}, Settled: true, Created: true}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("finished attempt finished again")
	}
	read, _ := h.v.ReadScratch(context.Background(), ReadScratchQuery{OperationID: original, Workspace: "work", Generation: 1})
	if read.Read != ScratchEnded || read.Engine != engine || read.Failure != unknown || a.st.created || h.l.records[original].settled {
		t.Fatal("second completion changed the original outcome", read, a.st.created, h.l.records[original].settled)
	}
}

func TestAdmitScratchConsumesAnAttemptOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	a := h.admit(t, nil, original)
	unknown := errors.New("outcome unknown")
	if _, err := h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Engine: &struct{}{}, Failure: unknown, Settled: true}); err != nil {
		t.Fatal(err)
	}
	first := *h.l.records[original]
	admit := func(id string, attempt *Attempt) {
		t.Helper()
		if out, err := h.v.AdmitScratch(context.Background(), AdmitScratchCommand{OperationID: id, Attempt: attempt}); !errors.Is(err, ErrUnavailable) || out.Admitted {
			t.Fatal("attempt admitted", id, out, err)
		}
	}
	// The settled attempt, under another ID, and a copy of it.
	admit(other, a)
	copied := *a
	admit(other, &copied)
	// The same attempt under its own ID once its record is gone.
	delete(h.l.records, original)
	admit(original, a)
	h.l.records[original] = &first
	// An attempt NewAttempt did not build, and a fresh one for another path.
	admit(other, &Attempt{workspace: "work", path: mutation.ScratchPath(other), generation: 1})
	wrong, _ := h.v.NewAttempt(context.Background(), NewAttemptCommand{Workspace: "work", Path: mutation.ScratchPath(original), Generation: 1})
	admit(other, wrong.Attempt)

	if r := h.l.records[original]; *r != first || r.attempt != a || !r.settled || r.failure != unknown {
		t.Fatal("first record changed", r)
	}
	if _, found := h.l.records[other]; found || len(h.l.claims) != 1 {
		t.Fatal("refused attempt inserted or claimed", h.l.claims)
	}
	if out, err := h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: other, Settled: true}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("refused attempt finished")
	}
	h.admit(t, nil, other)
}

func TestAdmitScratchRefusesAnotherServicesAttempt(t *testing.T) {
	first, second := newHarness(t, context.Background()), newHarness(t, context.Background())
	a := first.attempt(original)
	paused, resume := make(chan struct{}), make(chan struct{})
	first.l.decide = func() {
		close(paused)
		<-resume
	}
	admitted := make(chan bool, 1)
	go func() {
		out, err := first.v.AdmitScratch(context.Background(), AdmitScratchCommand{OperationID: original, Attempt: a})
		admitted <- err == nil && out.Admitted
	}()
	<-paused
	if out, err := second.v.AdmitScratch(context.Background(), AdmitScratchCommand{OperationID: original, Attempt: a}); !errors.Is(err, ErrUnavailable) || out.Admitted {
		close(resume)
		<-admitted
		t.Fatal("another service admitted the attempt", out, err)
	}
	close(resume)
	if !<-admitted {
		t.Fatal("the attempt's own service refused it")
	}
	if _, err := first.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Settled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := second.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Settled: true}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("the other service finished the attempt", err)
	}
	if len(first.l.records) != 1 || len(second.l.records) != 0 || len(first.l.claims) != 1 || len(second.l.claims) != 0 || !first.l.records[original].settled {
		t.Fatal("not exactly one insertion, claim and completion", first.l.records, second.l.records, first.l.claims, second.l.claims)
	}
	select {
	case <-a.st.done:
	default:
		t.Fatal("the attempt did not complete")
	}
}

func TestAdmitScratchRefusesACopyTakenBeforeTheFirstAdmission(t *testing.T) {
	h := newHarness(t, context.Background())
	a := h.attempt(original)
	earlier := *a
	if out, err := h.v.AdmitScratch(context.Background(), AdmitScratchCommand{OperationID: original, Attempt: a}); err != nil || !out.Admitted {
		t.Fatal(out, err)
	}
	if _, err := h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Settled: true}); err != nil {
		t.Fatal(err)
	}
	delete(h.l.records, original)
	claims := len(h.l.claims)
	if out, err := h.v.AdmitScratch(context.Background(), AdmitScratchCommand{OperationID: original, Attempt: &earlier}); !errors.Is(err, ErrUnavailable) || out.Admitted {
		t.Fatal("the earlier copy was admitted", out, err)
	}
	if len(h.l.claims) != claims || len(h.l.records) != 0 {
		t.Fatal("the earlier copy was claimed or inserted", h.l.claims, h.l.records)
	}
}
