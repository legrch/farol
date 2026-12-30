package ledger

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// recorded is one ledger record. The ledger reads it and ends a pending attempt
// only with its Gate held. Its payload stays with the record's owner.
type recorded[P any] interface {
	comparable
	// Entry is the record as the ledger's rules read it.
	Entry() ledger.Entry
	// Finish ends the attempt with its outcome.
	Finish(ledger.Outcome)
	// Rest is what stays of the record once it leaves memory, without its
	// attempt, and whether it may go at all.
	Rest() (P, bool)
}

// book is the bounded ledger itself: its records,
// at most ledger.Capacity of them in memory, and its admission state.
//
// records hold the live ones, order their admissions. rested hold what stays
// of those that left: enough to refuse the ID again and to send a later
// question to the journal. The rules that walk every record skip rested ones,
// which are settled and owe nothing, except that the first one a self-test
// may not stage beside stays in sight as withheld.
type book[P recorded[P]] struct {
	gate     Gate
	claims   *claim.Capability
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

// newBook returns an empty ledger over its ports.
func newBook[P recorded[P]](d Dependencies) (*book[P], error) {
	if d.Gate == nil || d.Claims == nil || d.Staging.Ready == nil || d.Staging.Pending == nil || d.Staging.Parent == nil || d.Staging.Retire == nil {
		return nil, errDependencies
	}
	return &book[P]{gate: d.Gate, claims: d.Claims, staging: d.Staging, records: make(map[string]P), rested: make(map[string]P)}, nil
}

// entries yields the entry of every record that can still matter to a rule.
// The caller holds the Gate.
func (l *book[P]) entries(yield func(ledger.Entry) bool) {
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
func (l *book[P]) lookup(id string) P {
	var missing P
	if record := l.records[id]; record != missing {
		return record
	}
	return l.rested[id]
}

// insert keeps a new record. The caller holds the Gate and has made room.
func (l *book[P]) insert(id string, record P) {
	l.records[id] = record
	l.order = append(l.order, id)
}

// room lets the oldest record that may rest leave a full memory. Without one
// the ledger stays full and the admission is refused. The caller holds the
// Gate.
func (l *book[P]) room() {
	if !ledger.Full(len(l.records)) {
		return
	}
	for n, id := range l.order {
		record := l.records[id]
		was := entry(record)
		if was.Missing {
			continue
		}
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
func entry[P recorded[P]](record P) ledger.Entry {
	var missing P
	if record == missing {
		return ledger.Entry{Missing: true}
	}
	return record.Entry()
}

// scratchPending reports a self-test scratch admission in progress. The
// caller holds the Gate.
func (l *book[P]) scratchPending() bool {
	return ledger.ScratchPending(l.staging.Pending(), l.entries)
}
