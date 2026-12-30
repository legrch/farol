package ledger

import (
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
// code never holds a Fields: only the test seam of Capability exposes it.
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

// Rest implements recorded. What stays once the journal can answer for the record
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

// Entry implements recorded.
func (r *row[M, P, S]) Entry() ledger.Entry { return (*Fields[M, P, S])(r).Entry() }

// Finish implements recorded.
func (r *row[M, P, S]) Finish(o ledger.Outcome) {
	phase := o.Phase()
	r.Failure, r.Pending, r.Settled = o.Failure, phase == ledger.Pending, phase == ledger.Settled
}

// access is the record accessors every attempt kind shares, around the kind's
// own attempt and pending record.
func accessorsOf[M mutating, P supervised, S targeted, A comparable](claim func(string) error, attempt func(*row[M, P, S]) A, pending func(A, *ledger.RunToken) *row[M, P, S]) accessors[*row[M, P, S], A] {
	return accessors[*row[M, P, S], A]{
		Attempt: attempt, New: pending, Claim: claim,
		Owner:   func(r *row[M, P, S]) *ledger.RunToken { return r.Run },
		Failure: func(r *row[M, P, S]) error { return r.Failure },
		Fail:    func(r *row[M, P, S], err error) { r.Failure = err },
		Settle:  func(r *row[M, P, S], settled bool) { r.Settled = settled },
	}
}
