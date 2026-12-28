package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Attempt is the self-test part of one scratch creation record: the edit
// identity its record is created with, then its original attempt. The rules
// read the identity from the record's entry. The attempt's state lives
// behind one pointer, so every copy of an Attempt is the same attempt.
type Attempt struct {
	workspace, path string
	generation      uint64
	st              *attempt // nil for an Attempt not built by newAttempt
}

// attempt is the original attempt's state. owner, the state of the service
// that built it, is set once; L, that service's ledger gate, guards the rest.
type attempt struct {
	owner     *state
	done      chan struct{} // closed when the original attempt ended, terminal publication included
	admitted  bool          // sticky once one admission inserted a record for the attempt
	created   bool          // the original creation completed durably
	attempted bool          // sticky once the original staging attempt is entered
	// engine is the original attempt's owner engine, kept for its
	// observation. This service never calls it and reads only its presence.
	engine any
}

// newAttempt is the pending scratch attempt of one creation, identified by its
// edit identity and bound to this service: only this service admits it, at
// most once.
func (v *Service) newAttempt(workspace, path string, generation uint64) *Attempt {
	return &Attempt{workspace: workspace, path: path, generation: generation, st: &attempt{owner: v.s, done: make(chan struct{})}}
}

// Workspace, Path and Generation are the attempt's edit identity.
func (a *Attempt) Workspace() string  { return a.workspace }
func (a *Attempt) Path() string       { return a.path }
func (a *Attempt) Generation() uint64 { return a.generation }

// beginScratch enters a scratch creation of operation in workspace before its
// approval refresh: inside run's fence, or, for a nil run, as the standalone
// preflight. A
// standalone creation holds the preflight when staging is configured and
// live and nothing else of the self-test is held; its call ends with the
// stage lifetime. A run's creation holds the run's call when the run is
// current, idle and live for exactly that operation and workspace; its call
// ends with the run, and if the run ended, End abandons it.
func (v *Service) beginScratch(ctx context.Context, run *Run, operation, workspace string) (*Call, error) {
	s := v.s
	var c *Call
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if run == nil {
			if !s.staging() || s.run != nil || s.preflight != nil || s.stagePending || s.closed(h.State()) {
				return
			}
			done := make(chan struct{})
			s.preflight = done
			c = v.preflight(ctx, s.lifetime, done)
			return
		}
		if s.run != run || run.state != s || run.operation != operation || run.workspace != workspace || run.active || run.ctx.Err() != nil || s.closed(h.State()) {
			return
		}
		c = v.call(ctx, run, run.enter(), false, func(h repo.LedgerHeld[*Attempt], _ bool) {
			if run.ctx.Err() != nil {
				s.abandon(run, h.Entry)
			}
		})
	})
	if c == nil {
		return nil, ErrUnavailable
	}
	return c, nil
}

// preflight bounds ctx by lifetime and clears the preflight under L at End.
func (v *Service) preflight(ctx, lifetime context.Context, done chan struct{}) *Call {
	bounded, cancel := context.WithCancel(ctx)
	stop := v.after(lifetime, cancel)
	ended := false // guarded by L
	return &Call{ctx: bounded, end: func(bool) {
		stop()
		cancel()
		v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
			if ended {
				return
			}
			ended = true
			v.s.preflight = nil
			close(done)
		})
	}}
}

// scratchReserved reports a recovery reservation, or, for the standalone
// creation of a nil run, a run that began after its preflight.
func (v *Service) scratchReserved(run *Run) bool {
	reserved := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		reserved = h.State().Reserved || run == nil && v.s.run != nil
	})
	return reserved
}

// admitScratch rechecks every exclusion, the ledger ceiling included, and
// inserts the pending record in one critical section; the view claims the
// operation ID after L is released. Any refusal returns ErrUnavailable and
// inserts and claims nothing. An attempt this service's newAttempt did not
// build is refused before any of its state is touched; one already admitted
// once, under any ID, or one whose path is not the operation's scratch path
// is refused under L. An admitted record whose claim was
// refused is returned admitted with that refusal: the caller must finish it.
func (v *Service) admitScratch(ctx context.Context, run *Run, operation string, a *Attempt) (bool, error) {
	if a == nil || a.st == nil || a.st.owner != v.s {
		return false, ErrUnavailable
	}
	s := v.s
	refusal, err := v.ledger.Admit(ctx, repo.LedgerAdmission[*Attempt]{OperationID: operation, Attempt: a, Owner: run.Owner(),
		Decide: func(h repo.LedgerHeld[*Attempt]) ledger.Refusal {
			if a.st.admitted || a.path != mutation.ScratchPath(operation) {
				return ledger.Staging
			}
			if !s.staging() || s.stageClosed || s.stagePending || s.closed(h.State()) || !h.Entry(operation).Missing || ledger.Full(h.Len()) || s.run != run || run != nil && (run.state != s || run.operation != operation || run.workspace != a.workspace || run.ctx.Err() != nil) {
				return ledger.Staging
			}
			if !priorsEligible(h, "") {
				return ledger.Staging
			}
			// The view inserts the record in this critical section.
			a.st.admitted = true
			return ledger.Admitted
		}})
	if refusal != ledger.Admitted {
		return false, ErrUnavailable
	}
	return true, err
}

// scratchEnd ends one admitted scratch attempt: its owner engine, if one was
// built, its error, whether its outcome is settled and whether the creation
// completed durably.
type scratchEnd struct {
	engine  any
	failure error
	settled bool
	created bool
}

// finishScratch ends the operation's attempt in one critical section and closes its done
// channel. Only a scratch attempt still pending ends: a missing or already
// finished one returns ErrUnavailable and keeps its original outcome.
func (v *Service) finishScratch(operation string, end scratchEnd) error {
	finished := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		a, _ := h.Attempt(operation)
		if a == nil || h.Entry(operation).Phase != ledger.Pending {
			return
		}
		a.st.engine = end.engine
		h.Finish(operation, ledger.Outcome{Failure: end.failure, Settled: end.settled})
		a.st.created = end.created
		close(a.st.done)
		finished = true
	})
	if !finished {
		return ErrUnavailable
	}
	return nil
}

// keepScratchCustody keeps the created scratch directory's custody and
// identity on the run, for its later checks and cleanup.
// Only the current run keeps it: another Run, a copy or a released run is
// refused with ErrUnavailable and its custody left as it was.
func (v *Service) keepScratchCustody(run *Run, custody store.ScratchDirectoryCustody, identity mutation.DirectoryIdentity) error {
	kept := false
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if kept = v.s.current(run); kept {
			run.scratchCustody, run.scratchIdentity = custody, identity
		}
	})
	if !kept {
		return ErrUnavailable
	}
	return nil
}

// ScratchRead is how an observation reads one scratch record.
type ScratchRead uint8

const (
	// ScratchAbsent: the operation has no record.
	ScratchAbsent ScratchRead = iota
	// ScratchCrossed: the record is not this scratch creation.
	ScratchCrossed
	// ScratchPending: the original attempt has not ended.
	ScratchPending
	// ScratchEnded: the original attempt ended; its engine and error follow.
	ScratchEnded
)

// scratchReading is one scratch record's reading and, once ended, the
// original attempt's engine and error.
type scratchReading struct {
	read    ScratchRead
	engine  any
	failure error
}

// readScratch reads the original attempt of one scratch creation by its exact
// identity. It allocates no lease and changes no record.
func (v *Service) readScratch(operation, workspace string, generation uint64) scratchReading {
	var out scratchReading
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		a, found := h.Attempt(operation)
		if !found {
			return
		}
		e := h.Entry(operation)
		if a == nil || e.Edit == nil || e.Edit.Workspace != workspace || e.Edit.Path != mutation.ScratchPath(operation) || e.Edit.Generation != generation {
			out.read = ScratchCrossed
			return
		}
		if e.Phase == ledger.Pending {
			out.read = ScratchPending
			return
		}
		out = scratchReading{read: ScratchEnded, engine: a.st.engine, failure: h.Failure(operation)}
	})
	return out
}
