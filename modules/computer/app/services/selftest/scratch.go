package selftest

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/modules/computer/domain/ledger"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// Attempt is the self-test part of one scratch creation record: the edit
// identity its record is created with, then its original attempt. The rules
// read the identity from the record's entry. The attempt's state lives
// behind one pointer, so every copy of an Attempt is the same attempt.
type Attempt struct {
	workspace, path string
	generation      uint64
	st              *attempt // nil for an Attempt not built by NewAttempt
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

// NewAttemptCommand is the edit identity of one scratch creation.
type NewAttemptCommand struct {
	Workspace, Path string
	Generation      uint64
}

// NewAttemptResult is the new pending attempt.
type NewAttemptResult struct{ Attempt *Attempt }

// NewAttempt is the pending scratch attempt of one creation, bound to this
// service: only this service admits it, at most once.
func (v *Service) NewAttempt(_ context.Context, cmd NewAttemptCommand) (*NewAttemptResult, error) {
	return &NewAttemptResult{Attempt: &Attempt{workspace: cmd.Workspace, path: cmd.Path, generation: cmd.Generation, st: &attempt{owner: v.s, done: make(chan struct{})}}}, nil
}

// Workspace, Path and Generation are the attempt's edit identity.
func (a *Attempt) Workspace() string  { return a.workspace }
func (a *Attempt) Path() string       { return a.path }
func (a *Attempt) Generation() uint64 { return a.generation }

// BeginScratchCommand enters one scratch creation: inside run's fence, or,
// for a nil Run, as the standalone preflight.
type BeginScratchCommand struct {
	Run                    *Run
	OperationID, Workspace string
}

// BeginScratchResult is the creation's call.
type BeginScratchResult struct{ *Call }

// BeginScratch enters a scratch creation before its approval refresh. A
// standalone creation holds the preflight when staging is configured and
// live and nothing else of the self-test is held; its call ends with the
// stage lifetime. A run's creation holds the run's call when the run is
// current, idle and live for exactly that operation and workspace; its call
// ends with the run, and if the run ended, End abandons it.
func (v *Service) BeginScratch(ctx context.Context, cmd BeginScratchCommand) (*BeginScratchResult, error) {
	s, run := v.s, cmd.Run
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
		if s.run != run || run.state != s || run.operation != cmd.OperationID || run.workspace != cmd.Workspace || run.active || run.ctx.Err() != nil || s.closed(h.State()) {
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
	return &BeginScratchResult{Call: c}, nil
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

// ScratchReservedQuery asks about the creation of Run, nil for standalone.
type ScratchReservedQuery struct{ Run *Run }

// ScratchReservedResult reports the creation reserved away.
type ScratchReservedResult struct{ Reserved bool }

// ScratchReserved reports a recovery reservation, or, for a standalone
// creation, a run that began after its preflight.
func (v *Service) ScratchReserved(_ context.Context, q ScratchReservedQuery) (*ScratchReservedResult, error) {
	reserved := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		reserved = h.State().Reserved || q.Run == nil && v.s.run != nil
	})
	return &ScratchReservedResult{Reserved: reserved}, nil
}

// AdmitScratchCommand admits the pending record of one scratch creation.
type AdmitScratchCommand struct {
	Run         *Run
	OperationID string
	Attempt     *Attempt
}

// AdmitScratchResult reports the pending record inserted.
type AdmitScratchResult struct{ Admitted bool }

// AdmitScratch rechecks every exclusion, the ledger ceiling included, and
// inserts the pending record in one critical section; the view claims the
// operation ID after L is released. Any refusal returns ErrUnavailable and
// inserts and claims nothing. An attempt this service's NewAttempt did not
// build is refused before any of its state is touched; one already admitted
// once, under any ID, or one whose path is not the operation's scratch path
// is refused under L. An admitted record whose claim was
// refused is returned admitted with that refusal: the caller must finish it.
func (v *Service) AdmitScratch(ctx context.Context, cmd AdmitScratchCommand) (*AdmitScratchResult, error) {
	a := cmd.Attempt
	if a == nil || a.st == nil || a.st.owner != v.s {
		return &AdmitScratchResult{}, ErrUnavailable
	}
	s, run := v.s, cmd.Run
	refusal, err := v.ledger.Admit(ctx, repo.LedgerAdmission[*Attempt]{OperationID: cmd.OperationID, Attempt: a, Owner: run.Owner(),
		Decide: func(h repo.LedgerHeld[*Attempt]) ledger.Refusal {
			if a.st.admitted || a.path != mutation.ScratchPath(cmd.OperationID) {
				return ledger.Staging
			}
			// Kept until mutation-history retention (doc 39) bounds the on-disk inventory.
			if !s.staging() || s.stageClosed || s.stagePending || s.closed(h.State()) || !h.Entry(cmd.OperationID).Missing || ledger.Full(h.Len()) || s.run != run || run != nil && (run.state != s || run.operation != cmd.OperationID || run.workspace != a.workspace || run.ctx.Err() != nil) {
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
		return &AdmitScratchResult{}, ErrUnavailable
	}
	return &AdmitScratchResult{Admitted: true}, err
}

// FinishScratchCommand ends one admitted scratch attempt: its owner engine,
// if one was built, its error, whether its outcome is settled and whether
// the creation completed durably.
type FinishScratchCommand struct {
	OperationID string
	Engine      any
	Failure     error
	Settled     bool
	Created     bool
}

// FinishScratchResult is empty: the attempt ended.
type FinishScratchResult struct{}

// FinishScratch ends the attempt in one critical section and closes its done
// channel. Only a scratch attempt still pending ends: a missing or already
// finished one returns ErrUnavailable and keeps its original outcome.
func (v *Service) FinishScratch(_ context.Context, cmd FinishScratchCommand) (*FinishScratchResult, error) {
	finished := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		a, _ := h.Attempt(cmd.OperationID)
		if a == nil || h.Entry(cmd.OperationID).Phase != ledger.Pending {
			return
		}
		a.st.engine = cmd.Engine
		h.Finish(cmd.OperationID, ledger.Outcome{Failure: cmd.Failure, Settled: cmd.Settled})
		a.st.created = cmd.Created
		close(a.st.done)
		finished = true
	})
	if !finished {
		return nil, ErrUnavailable
	}
	return &FinishScratchResult{}, nil
}

// KeepScratchCustodyCommand keeps the created scratch directory's custody
// and identity on Run.
type KeepScratchCustodyCommand struct {
	Run      *Run
	Custody  store.ScratchDirectoryCustody
	Identity mutation.DirectoryIdentity
}

// KeepScratchCustodyResult is empty: the custody is kept.
type KeepScratchCustodyResult struct{}

// KeepScratchCustody keeps the created scratch directory's custody and
// identity on the run, for its later checks and cleanup.
// Only the current run keeps it: another Run, a copy or a released run is
// refused with ErrUnavailable and its custody left as it was.
func (v *Service) KeepScratchCustody(_ context.Context, cmd KeepScratchCustodyCommand) (*KeepScratchCustodyResult, error) {
	kept := false
	v.ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if kept = v.s.current(cmd.Run); kept {
			cmd.Run.scratchCustody, cmd.Run.scratchIdentity = cmd.Custody, cmd.Identity
		}
	})
	if !kept {
		return nil, ErrUnavailable
	}
	return &KeepScratchCustodyResult{}, nil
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

// ReadScratchQuery observes one scratch creation by its exact identity.
type ReadScratchQuery struct {
	OperationID, Workspace string
	Generation             uint64
}

// ReadScratchResult is the record's reading and, once ended, the original
// attempt's engine and error.
type ReadScratchResult struct {
	Read    ScratchRead
	Engine  any
	Failure error
}

// ReadScratch reads the original attempt only. It allocates no lease and
// changes no record.
func (v *Service) ReadScratch(_ context.Context, q ReadScratchQuery) (*ReadScratchResult, error) {
	var out ReadScratchResult
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		a, found := h.Attempt(q.OperationID)
		if !found {
			return
		}
		e := h.Entry(q.OperationID)
		if a == nil || e.Edit == nil || e.Edit.Workspace != q.Workspace || e.Edit.Path != mutation.ScratchPath(q.OperationID) || e.Edit.Generation != q.Generation {
			out.Read = ScratchCrossed
			return
		}
		if e.Phase == ledger.Pending {
			out.Read = ScratchPending
			return
		}
		out = ReadScratchResult{Read: ScratchEnded, Engine: a.st.engine, Failure: h.Failure(q.OperationID)}
	})
	return &out, nil
}
