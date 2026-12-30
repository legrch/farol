package selftest

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// owns reports whether run owns admission, with the ledger gate held.
func (h *harness) owns(run *Run) (owns bool) {
	h.l.With(func(repo.LedgerHeld[*Attempt]) {
		out, _ := ForRun(h.v, run).Owns(context.Background(), OwnsQuery{})
		owns = out.Owns
	})
	return owns
}

func TestOwnsOnlyInsideTheCurrentRunsCall(t *testing.T) {
	h := newHarness(t, context.Background())
	if h.owns(nil) {
		t.Fatal("no run owns admission")
	}
	run := h.begin(t)
	if h.owns(run) {
		t.Fatal("idle run owns admission")
	}
	call, err := h.v.beginScratch(context.Background(), run, original, "work")
	if err != nil {
		t.Fatal(err)
	}
	if !h.owns(run) {
		t.Fatal("active run does not own admission")
	}
	h.v.s.stagePending = true
	if h.owns(run) {
		t.Fatal("run owns admission beside a held stage")
	}
	h.v.s.stagePending = false
	other := newHarness(t, context.Background())
	if out, _ := ForRun(other.v, run).Owns(context.Background(), OwnsQuery{}); out.Owns {
		t.Fatal("run owns another service's admission")
	}
	call.End()
}
