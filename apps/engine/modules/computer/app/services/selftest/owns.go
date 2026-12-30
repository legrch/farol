package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// BoundRun checks admission and releases an unused run against one service.
type BoundRun struct {
	service *Service
	run     *Run
}

func ForRun(v *Service, run *Run) BoundRun {
	return BoundRun{service: v, run: run}
}

// OwnsQuery asks whether the bound run owns admission now.
type OwnsQuery struct{}

// OwnsResult reports whether the run owns admission.
type OwnsResult struct{ Owns bool }

// Owns reports, with L held, whether run may admit one more attempt of its
// own: it is the current run, inside one of its calls, live and not yet
// cleaning up, and no stage or preflight is held. The connector process and
// mutation services call it inside their Decide; it never takes L.
func (on BoundRun) Owns(_ context.Context, _ OwnsQuery) (*OwnsResult, error) {
	s, run := on.service.s, on.run
	return &OwnsResult{Owns: run != nil && s.run == run && run.state == s && run.active && run.ctx.Err() == nil && !run.cleanupStarted && !s.stagePending && !s.stageClosed && s.preflight == nil}, nil
}

// ownerOf is the run an operation's record keeps, nil for none.
func ownerOf(h repo.LedgerHeld[*Attempt], id string) (owner *ledger.RunToken) {
	h.Records()(func(key string, _ ledger.Entry, o *ledger.RunToken) bool {
		if key == id {
			owner = o
			return false
		}
		return true
	})
	return owner
}

// priorsEligible reports every record but skip eligible for staging beside.
func priorsEligible(h repo.LedgerHeld[*Attempt], skip string) bool {
	eligible := true
	h.Records()(func(id string, e ledger.Entry, _ *ledger.RunToken) bool {
		if id != skip && !ledger.StagingEligible(e) {
			eligible = false
		}
		return eligible
	})
	return eligible
}

// own reads run's own scratch record and reports it a durably created,
// settled scratch creation of run. The caller holds L.
func own(h repo.LedgerHeld[*Attempt], run *Run) (*Attempt, ledger.Entry, bool) {
	a, _ := h.Attempt(run.operation)
	e := h.Entry(run.operation)
	return a, e, a != nil && e.Edit != nil && a.st.created && ownerOf(h, run.operation) == run.Owner() && e.Phase == ledger.Settled
}

// current reports run as this state's current run. The caller holds L.
func (s *state) current(run *Run) bool { return run != nil && s.run == run && run.state == s }

// fenced reports run current, idle, live and not cleaning up, with no stage
// held and the ledger admitting. The caller holds L.
func (s *state) fenced(h repo.LedgerHeld[*Attempt], run *Run) bool {
	return run != nil && s.run == run && run.state == s && !run.active && !run.cleanupStarted && run.ctx.Err() == nil && !s.stagePending && !s.closed(h.State())
}

// scratchHeld reports the run's scratch directory custody kept.
func (r *Run) scratchHeld() bool {
	return r.scratchCustody != nil && r.scratchIdentity.Valid()
}

// scratchPath is the run's own scratch path.
func (r *Run) scratchPath() string { return mutation.ScratchPath(r.operation) }
