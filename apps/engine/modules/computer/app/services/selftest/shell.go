package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// beginShell reserves one shell check inside the original whole-run fence,
// when run is fenced and its own creation is settled with its engine at its
// own scratch path. A process result is not proof that its collector or
// descendants have settled; cleanup checks those owners independently. claim
// binds the check to the run, at most once; it runs with L held and must only
// take the check's own lock.
func (v *Service) beginShell(ctx context.Context, r *Run, claim func() bool) (*Call, error) {
	s := v.s
	var out *Call
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if claim == nil || !s.fenced(h, r) {
			return
		}
		a, e, ok := own(h, r)
		if !ok || a.st.engine == nil || e.Edit.Path != r.scratchPath() || !claim() {
			return
		}
		out = v.call(ctx, r, r.enter(), false, nil)
	})
	if out == nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

// shellCollection is the original collection of a shell check's process, nil
// when the record has no process collector.
func (v *Service) shellCollection(operation string) <-chan struct{} {
	var done <-chan struct{}
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if e := h.Entry(operation); !e.Missing && e.Process != nil {
			done = e.Process.Collection
		}
	})
	return done
}

// shellSettled reports a shell check's process settled with its collection,
// cancellation and publication all certain.
func (v *Service) shellSettled(operation string) bool {
	settled := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) { settled = ledger.ProcessSettled(h.Entry(operation)) })
	return settled
}
