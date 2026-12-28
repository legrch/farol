package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// The one operation record lives here: Settings edits, connector mutations,
// processes and self-test scratch creations share it, one ledger, one lock
// and one claim set. The attempt types stay with their own services; the
// record only keeps them and reads what the ledger's rules need.

// targeted is an attempt with a file target, a mutation or a scratch
// creation. The zero value is no attempt.
type targeted interface {
	comparable
	Workspace() string
	Path() string
	Generation() uint64
}

// mutating is a mutation attempt. Earlier says that the journal held its operation
// before it, Unran that it ended without an engine: the journal then holds
// nothing of it, and only the record can tell its refusal.
type mutating interface {
	targeted
	Earlier() bool
	Unran() bool
}

// supervised is a process attempt. Earlier is that of mutating. A command has no
// Unran: its reads never tell the refusal it ended with, so nothing of a command
// that never ran has to outlive its record.
type supervised interface {
	comparable
	Generation() uint64
	Process() ledger.Process
	Earlier() bool
}

// Fields is the data of one record, guarded by the ledger Gate. Production
// code never holds a Fields: only the test seam of Records exposes it.
type Fields[M mutating, P supervised, S targeted] struct {
	Workspace, Path  string
	Generation       uint64
	Pending, Settled bool
	ConnectorScope   bool
	// Observer reads a finished Settings edit's retained outcome.
	Observer repo.SettingsObserver
	Mutation M
	Process  P
	Stage    S // the self-test scratch creation, set only by its admission
	// Run is the self-test run the record keeps.
	Run     *ledger.RunToken
	Failure error
	// Rested marks what stays of a record that left memory.
	Rested bool
}

// Entry reads the record for the ledger's rules, which run with the Gate
// held.
func (f *Fields[M, P, S]) Entry() ledger.Entry {
	if f == nil {
		return ledger.Entry{Missing: true}
	}
	var stage S
	var process P
	var mutation M
	entry := ledger.Entry{Phase: ledger.PhaseOf(f.Pending, f.Settled), Scratch: f.Stage != stage, Failed: f.Failure != nil,
		Edit: ledger.SettingsEdit(f.ConnectorScope, f.Workspace, f.Path, f.Generation)}
	if f.Process != process {
		facts := f.Process.Process()
		entry.Process = &facts
	}
	entry.Rested = f.Rested
	entry.Earlier = f.Rested || f.Mutation != mutation && f.Mutation.Earlier() || f.Process != process && f.Process.Earlier()
	return entry
}

// Rest implements Record. What stays once the journal can answer for the record
// is the mark that it left and, for a mutation that never ran, its refusal. A
// self-test run's record stays whole.
func (r *row[M, P, S]) Rest() (*row[M, P, S], bool) {
	was := r.Entry()
	if !ledger.Rests(was) || r.Run != nil {
		return nil, false
	}
	kept := &row[M, P, S]{Settled: true, ConnectorScope: true, Rested: true}
	var mutation M
	if r.Mutation != mutation && !was.Earlier && r.Mutation.Unran() {
		kept.Failure = r.Failure
	}
	return kept, true
}

// row is one ledger record.
type row[M mutating, P supervised, S targeted] Fields[M, P, S]

// Entry implements Record.
func (r *row[M, P, S]) Entry() ledger.Entry { return (*Fields[M, P, S])(r).Entry() }

// Finish implements Record.
func (r *row[M, P, S]) Finish(o ledger.Outcome) {
	phase := o.Phase()
	r.Failure, r.Pending, r.Settled = o.Failure, phase == ledger.Pending, phase == ledger.Settled
}

// Records is the operation ledger of one Settings mutation owner over its own
// record. It hands out one View per attempt kind, all over the same ledger,
// and the recovery and Settings operations on it.
type Records[M mutating, P supervised, S targeted] struct {
	ledger    *Ledger[*row[M, P, S]]
	mutations *View[*row[M, P, S], M]
	processes *View[*row[M, P, S], P]
	stages    *View[*row[M, P, S], S]
}

// NewRecords returns an empty ledger over its ports and its three views.
// claim is how a view claims an operation ID in the root's one claim set; a
// Settings edit claims in the ledger's own Claims.
func NewRecords[M mutating, P supervised, S targeted](d LedgerDependencies, claim func(string) error) (*Records[M, P, S], error) {
	l, err := NewLedger[*row[M, P, S]](d)
	if err != nil {
		return nil, err
	}
	out := &Records[M, P, S]{ledger: l}
	out.mutations, err = NewView(l, access(claim,
		func(r *row[M, P, S]) M { return r.Mutation },
		func(a M, run *ledger.RunToken) *row[M, P, S] {
			return &row[M, P, S]{Workspace: a.Workspace(), Path: a.Path(), Generation: a.Generation(), Pending: true, ConnectorScope: true, Run: run, Mutation: a}
		}))
	if err != nil {
		return nil, err
	}
	out.processes, err = NewView(l, access(claim,
		func(r *row[M, P, S]) P { return r.Process },
		func(a P, run *ledger.RunToken) *row[M, P, S] {
			return &row[M, P, S]{Generation: a.Generation(), Pending: true, ConnectorScope: true, Run: run, Process: a}
		}))
	if err != nil {
		return nil, err
	}
	out.stages, err = NewView(l, access(claim,
		func(r *row[M, P, S]) S { return r.Stage },
		func(a S, run *ledger.RunToken) *row[M, P, S] {
			return &row[M, P, S]{Workspace: a.Workspace(), Path: a.Path(), Generation: a.Generation(), Pending: true, Stage: a, Run: run}
		}))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// access is the record accessors every attempt kind shares, around the kind's
// own attempt and pending record.
func access[M mutating, P supervised, S targeted, A comparable](claim func(string) error, attempt func(*row[M, P, S]) A, pending func(A, *ledger.RunToken) *row[M, P, S]) Access[*row[M, P, S], A] {
	return Access[*row[M, P, S], A]{
		Attempt: attempt, New: pending, Claim: claim,
		Owner:   func(r *row[M, P, S]) *ledger.RunToken { return r.Run },
		Failure: func(r *row[M, P, S]) error { return r.Failure },
		Fail:    func(r *row[M, P, S], err error) { r.Failure = err },
		Settle:  func(r *row[M, P, S], settled bool) { r.Settled = settled },
	}
}

// Mutations is the connector mutation view. A nil Records has none.
func (r *Records[M, P, S]) Mutations() (repo.Ledger[M], error) {
	if r == nil {
		return nil, ErrDependencies
	}
	return r.mutations, nil
}

// Processes is the connector process view. A nil Records has none.
func (r *Records[M, P, S]) Processes() (repo.Ledger[P], error) {
	if r == nil {
		return nil, ErrDependencies
	}
	return r.processes, nil
}

// Stages is the self-test scratch view. A nil Records has none.
func (r *Records[M, P, S]) Stages() (repo.Ledger[S], error) {
	if r == nil {
		return nil, ErrDependencies
	}
	return r.stages, nil
}

// Freeze freezes the ledger for retirement.
func (r *Records[M, P, S]) Freeze(ctx context.Context, cmd FreezeCommand) (*FreezeResult, error) {
	return r.ledger.Freeze(ctx, cmd)
}

// RecoveryDisposition, ReserveRecovery and ReleaseRecovery are the ledger as
// a closed connector slot's recovery reaches it: repo.ConnectorLedger.
func (r *Records[M, P, S]) RecoveryDisposition(ctx context.Context, reserved bool) (ledger.Disposition, error) {
	out, err := r.ledger.RecoveryDisposition(ctx, RecoveryDispositionQuery{Reserved: reserved})
	if err != nil {
		return "", err
	}
	return out.Disposition, nil
}

// ReserveRecovery reserves the settled ledger and reports whether it did.
func (r *Records[M, P, S]) ReserveRecovery(ctx context.Context) (bool, error) {
	out, err := r.ledger.ReserveRecovery(ctx, ReserveRecoveryCommand{})
	if err != nil {
		return false, err
	}
	return out.Reserved, nil
}

// ReleaseRecovery ends the recovery reservation an Open took on this ledger.
func (r *Records[M, P, S]) ReleaseRecovery() {
	_, _ = r.ledger.ReleaseRecovery(context.Background(), ReleaseRecoveryCommand{})
}

// CheckEdit, AdmitEdit, ReadEdit and SettleEdit are repo.SettingsLedger.
func (r *Records[M, P, S]) CheckEdit(ctx context.Context) (ledger.Refusal, error) {
	// A failed check or admission never reads as Admitted, the zero Refusal.
	out, err := r.ledger.CheckSettingsEdit(ctx, CheckSettingsEditQuery{})
	if err != nil {
		return ledger.Frozen, err
	}
	return out.Refusal, nil
}

// AdmitEdit inserts the pending record of one Settings edit and claims it.
func (r *Records[M, P, S]) AdmitEdit(ctx context.Context, operation string, edit ledger.Edit) (ledger.Refusal, repo.SettingsAdmission, error) {
	pending := &row[M, P, S]{Workspace: edit.Workspace, Path: edit.Path, Generation: edit.Generation, Pending: true}
	out, err := r.ledger.AdmitSettingsEdit(ctx, AdmitSettingsEditCommand[*row[M, P, S]]{OperationID: operation, Record: pending})
	if err != nil {
		return ledger.Frozen, nil, err
	}
	if out.Refusal != ledger.Admitted {
		return out.Refusal, nil, nil
	}
	return out.Refusal, admitted[M, P, S]{admission: out.Admission}, nil
}

// admitted finishes one admitted edit on its own record.
type admitted[M mutating, P supervised, S targeted] struct {
	admission *Admission[*row[M, P, S]]
}

// Finish implements repo.SettingsAdmission. A second Finish changes nothing.
func (a admitted[M, P, S]) Finish(ctx context.Context, outcome ledger.Outcome, observer repo.SettingsObserver) {
	_, _ = a.admission.Finish(ctx, FinishCommand[*row[M, P, S]]{Outcome: outcome,
		Retain: func(r *row[M, P, S]) { r.Observer = observer }})
}

// ReadEdit judges the operation's record for the observation of edit.
func (r *Records[M, P, S]) ReadEdit(ctx context.Context, operation string, edit ledger.Edit) (repo.SettingsRecord, error) {
	var kept repo.SettingsRecord
	out, err := r.ledger.ReadSettingsEdit(ctx, ReadSettingsEditQuery[*row[M, P, S]]{OperationID: operation, Edit: edit,
		Read: func(found *row[M, P, S]) { kept.Observer, kept.Failure = found.Observer, found.Failure }})
	if err != nil {
		return repo.SettingsRecord{}, err
	}
	kept.Found, kept.Read = out.Found, out.Read
	return kept, nil
}

// SettleEdit settles the finished record of exactly edit.
func (r *Records[M, P, S]) SettleEdit(ctx context.Context, operation string, edit ledger.Edit) error {
	_, err := r.ledger.SettleSettingsEdit(ctx, SettleSettingsEditCommand[*row[M, P, S]]{OperationID: operation, Edit: edit,
		Settle: func(found *row[M, P, S]) { found.Settled = true }})
	return err
}
