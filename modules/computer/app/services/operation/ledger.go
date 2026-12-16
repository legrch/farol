package operation

import "github.com/legrch/farol/modules/computer/domain/ledger"

// Record is one ledger record. The ledger reads it and ends a pending attempt
// only with its Gate held. Its payload stays with the record's owner.
type Record interface {
	comparable
	// Entry is the record as the ledger's rules read it.
	Entry() ledger.Entry
	// Finish ends the attempt with its outcome.
	Finish(ledger.Outcome)
}

// Staging is the self-test state the ledger's rules read, guarded by the
// ledger Gate: each function is called only with that Gate held and must not
// call the Ledger. Ready reports the ledger's repository, workspace and
// digester; Pending a held stage, run or preflight; Parent the self-test
// parent's disposition. Retire runs once, when the ledger freezes: it
// abandons a run that admitted nothing, reading records through entry, and
// reports whether self-test work is still held.
type Staging struct {
	Ready   func() bool
	Pending func() bool
	Parent  func() string
	Retire  func(entry func(id string) ledger.Entry) bool
}

// LedgerDependencies are a Ledger's ports: its one Gate, the claim set of
// its root and the self-test state.
type LedgerDependencies struct {
	Gate    Gate
	Claims  *Service
	Staging Staging
}

// Ledger is the operation ledger of one Settings mutation owner: its records,
// at most ledger.Capacity of them, and its admission state.
type Ledger[P Record] struct {
	gate    Gate
	claims  *Service
	staging Staging
	records map[string]P
	state   ledger.State
}

// NewLedger returns an empty ledger over its ports.
func NewLedger[P Record](d LedgerDependencies) (*Ledger[P], error) {
	if d.Gate == nil || d.Claims == nil || d.Staging.Ready == nil || d.Staging.Pending == nil || d.Staging.Parent == nil || d.Staging.Retire == nil {
		return nil, ErrDependencies
	}
	return &Ledger[P]{gate: d.Gate, claims: d.Claims, staging: d.Staging, records: make(map[string]P)}, nil
}

// entries yields every record's entry. The caller holds the Gate.
func (l *Ledger[P]) entries(yield func(ledger.Entry) bool) {
	for _, record := range l.records {
		if !yield(entry(record)) {
			return
		}
	}
}

// entry reads one record; a key without a record is Missing.
func entry[P Record](record P) ledger.Entry {
	var missing P
	if record == missing {
		return ledger.Entry{Missing: true}
	}
	return record.Entry()
}

// scratchPending reports a self-test scratch admission in progress. The
// caller holds the Gate.
func (l *Ledger[P]) scratchPending() bool {
	return ledger.ScratchPending(l.staging.Pending(), l.entries)
}
