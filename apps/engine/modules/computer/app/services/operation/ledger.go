package operation

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// Record is one ledger record. The ledger reads it and ends a pending attempt
// only with its Gate held. Its payload stays with the record's owner.
type Record interface {
	comparable
	// Entry is the record as the ledger's rules read it.
	Entry() ledger.Entry
	// Finish ends the attempt with its outcome.
	Finish(ledger.Outcome)
}

// rester is a record that can leave memory: Rest returns what stays of it,
// without its attempt, and whether it may go at all.
type rester[P any] interface{ Rest() (P, bool) }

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
// at most ledger.Capacity of them in memory, and its admission state.
//
// records hold the live ones, order their admissions. rested hold what stays
// of those that left: enough to refuse the ID again and to send a later
// question to the journal. The rules that walk every record skip rested ones,
// which are settled and owe nothing, except that the first one a self-test
// may not stage beside stays in sight as withheld.
type Ledger[P Record] struct {
	gate     Gate
	claims   *Service
	staging  Staging
	records  map[string]P
	order    []string
	rested   map[string]P
	withheld *withheld
	state    ledger.State
}

// withheld is a rested record as it was, kept for the self-test rules.
type withheld struct {
	id    string
	entry ledger.Entry
}

// NewLedger returns an empty ledger over its ports.
func NewLedger[P Record](d LedgerDependencies) (*Ledger[P], error) {
	if d.Gate == nil || d.Claims == nil || d.Staging.Ready == nil || d.Staging.Pending == nil || d.Staging.Parent == nil || d.Staging.Retire == nil {
		return nil, ErrDependencies
	}
	return &Ledger[P]{gate: d.Gate, claims: d.Claims, staging: d.Staging, records: make(map[string]P), rested: make(map[string]P)}, nil
}

// entries yields the entry of every record that can still matter to a rule.
// The caller holds the Gate.
func (l *Ledger[P]) entries(yield func(ledger.Entry) bool) {
	for _, record := range l.records {
		if !yield(entry(record)) {
			return
		}
	}
	if l.withheld != nil {
		yield(l.withheld.entry)
	}
}

// lookup is the operation's record, rested or not, the zero P for none. The
// caller holds the Gate.
func (l *Ledger[P]) lookup(id string) P {
	var missing P
	if record := l.records[id]; record != missing {
		return record
	}
	return l.rested[id]
}

// insert keeps a new record. The caller holds the Gate and has made room.
func (l *Ledger[P]) insert(id string, record P) {
	l.records[id] = record
	l.order = append(l.order, id)
}

// room lets the oldest record that may rest leave a full memory. Without one
// the ledger stays full and the admission is refused. The caller holds the
// Gate.
func (l *Ledger[P]) room() {
	if !ledger.Full(len(l.records)) {
		return
	}
	for n, id := range l.order {
		record, ok := any(l.records[id]).(rester[P])
		if !ok {
			continue
		}
		was := entry(l.records[id])
		kept, ok := record.Rest()
		if !ok {
			continue
		}
		delete(l.records, id)
		l.rested[id] = kept
		l.order = slices.Delete(l.order, n, n+1)
		if l.withheld == nil && !ledger.StagingEligible(was) {
			l.withheld = &withheld{id: id, entry: was}
		}
		return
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
