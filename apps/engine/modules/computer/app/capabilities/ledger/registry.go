package ledger

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// The one operation record lives here: Settings edits, connector mutations
// and processes share it, one ledger, one lock and one claim set. The attempt types stay with their own services; the
// record only keeps them and reads what the ledger's rules need.

// targeted is an attempt with a file target. The zero value is no attempt.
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
	Client() identity.Client
	targeted
	Earlier() bool
	Unran() bool
}

// supervised is a process attempt. Earlier is that of mutating. A command has no
// Unran: its reads never tell the refusal it ended with, so nothing of a command
// that never ran has to outlive its record.
type supervised interface {
	Client() identity.Client
	comparable
	Generation() uint64
	Process() ledger.Process
	Earlier() bool
}

// row is one ledger record, guarded by the ledger Gate.
type row[M mutating, P supervised] struct {
	Client         identity.Client
	Workspace      string
	Path           string
	Generation     uint64
	Pending        bool
	Settled        bool
	ConnectorScope bool
	// Observer reads a finished Settings edit's retained outcome.
	Observer repoport.SettingsObserver
	Mutation M
	Process  P
	Failure  error
	// Rested marks what stays of a record that left memory.
	Rested bool
}

// Entry implements recorded. It reads the record for the ledger's rules, which
// run with the Gate held.
func (f *row[M, P]) Entry() ledger.Entry {
	if f == nil {
		return ledger.Entry{Missing: true}
	}
	var process P
	var mutation M
	entry := ledger.Entry{
		Client: f.Client,
		Phase:  ledger.PhaseOf(f.Pending, f.Settled),
		Edit:   ledger.SettingsEdit(f.ConnectorScope, f.Workspace, f.Path, f.Generation),
	}
	if f.Process != process {
		facts := f.Process.Process()
		entry.Process = &facts
	}
	entry.Rested = f.Rested
	entry.Earlier = f.Rested || f.Mutation != mutation && f.Mutation.Earlier() || f.Process != process && f.Process.Earlier()
	return entry
}

// Rest keeps the client after eviction. An edit that never ran also keeps its refusal.
func (r *row[M, P]) Rest() (*row[M, P], bool) {
	was := r.Entry()
	if !ledger.Rests(was) {
		return nil, false
	}
	kept := &row[M, P]{
		Client:         r.Client,
		Settled:        true,
		ConnectorScope: true,
		Rested:         true,
	}
	var mutation M
	if r.Mutation != mutation && !was.Earlier && r.Mutation.Unran() {
		kept.Failure = r.Failure
	}
	return kept, true
}

// Finish implements recorded.
func (r *row[M, P]) Finish(o ledger.Outcome) {
	phase := o.Phase()
	r.Failure, r.Pending, r.Settled = o.Failure, phase == ledger.Pending, phase == ledger.Settled
}

// access is the record accessors every attempt kind shares, around the kind's
// own attempt and pending record.
func accessorsOf[M mutating, P supervised, A comparable](claim capabilityport.Operations, attempt func(*row[M, P]) A, pending func(A) *row[M, P]) accessors[*row[M, P], A] {
	return accessors[*row[M, P], A]{
		Attempt: attempt,
		New:     pending,
		Claim:   claim,
		Failure: func(r *row[M, P]) error { return r.Failure },
		Fail:    func(r *row[M, P], err error) { r.Failure = err },
		Settle:  func(r *row[M, P], settled bool) { r.Settled = settled },
	}
}
